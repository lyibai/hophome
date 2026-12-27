//go:build cgo

// macOS：ScreenCaptureKit 采集（13+），登录窗口里不可用时退回 CGDisplayStream；CGEvent 注入键鼠；NSPasteboard 剪贴板
#include "mac.h"
#include "plat.h"
#include "plat_darwin.h"
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <sys/time.h>
#include <unistd.h>
#include <dlfcn.h>
#include <math.h>

#define BGRA 0x42475241 /* 'BGRA' */
#define POOL NSAutoreleasePool *pool_ = [[NSAutoreleasePool alloc] init]
#define DRAIN [pool_ drain]
#define NS(s) [NSString stringWithUTF8String:(s)]

static void init(void) { static dispatch_once_t o; dispatch_once(&o, ^{ CGMainDisplayID(); NSApplicationLoad(); }); }
static double now(void) { struct timeval t; gettimeofday(&t, NULL); return t.tv_sec + t.tv_usec / 1e6; }

/* ---------- 显示器 ----------
   画面按像素采集，macOS 的鼠标坐标按点计算，每块屏的比例还可能不同。
   对上层统一成：第 i 块屏的左上角是 (i*SPAN, 0)，单位是采集到的像素，注入鼠标时再换算 */
#define SPAN 65536
#define MAXD 16
static pthread_mutex_t dmu = PTHREAD_MUTEX_INITIALIZER;
static struct { CGDirectDisplayID id; CGRect r; double native, scale; int w, h; } D[MAXD];
static int nd, gen; static int dark /* 隐私屏开着；持 dmu 访问 */, dim(void);
static int want[MAXD]; /* 操作者选的画面宽度，0=自动 */
#define AUTOPX 5300000 /* 超过这么多像素（5K 屏）默认按点数采集，否则关键帧太大 */

static void scan(void) { /* 持锁调用 */
  init();
  CGDirectDisplayID ids[MAXD]; uint32_t n = 0;
  if (CGGetActiveDisplayList(MAXD, ids, &n)) n = 0;
  int ch = (int)n != nd;
  for (uint32_t i = 0; i < n; i++) {
    CGRect r = CGDisplayBounds(ids[i]);
    if (r.size.width < 1 || r.size.height < 1) { r.size.width = 1; r.size.height = 1; }
    CGDisplayModeRef m = CGDisplayCopyDisplayMode(ids[i]);
    double pw = m ? (double)CGDisplayModeGetPixelWidth(m) : r.size.width;
    if (m) CGDisplayModeRelease(m);
    double nat = pw / r.size.width; if (nat < 1) nat = 1;
    double s = want[i] ? want[i] / r.size.width : (nat * nat * r.size.width * r.size.height > AUTOPX ? 1 : nat);
    if (s > nat) s = nat;
    int w = (int)(r.size.width * s + .5) & ~1, h = (int)(r.size.height * s + .5) & ~1;
    if (D[i].id != ids[i] || D[i].w != w || D[i].h != h || memcmp(&D[i].r, &r, sizeof r)) ch = 1;
    D[i].id = ids[i]; D[i].r = r; D[i].native = nat; D[i].scale = s; D[i].w = w; D[i].h = h;
  }
  nd = (int)n; if (ch) gen++;
}
int or_displays(int *b, int max) {
  pthread_mutex_lock(&dmu); scan();
  int n = nd < max ? nd : max;
  for (int i = 0; i < n; i++) { b[i * 4] = i * SPAN; b[i * 4 + 1] = 0; b[i * 4 + 2] = D[i].w; b[i * 4 + 3] = D[i].h; }
  pthread_mutex_unlock(&dmu); return n;
}
/* 「分辨率」只改变采集的清晰度，不动用户的显示设置 */
int or_modes(int d, int *wh, int max) {
  pthread_mutex_lock(&dmu); scan(); int n = 0; if (d < 0) d = 0;
  if (d < nd && max >= 3) {
    double f[3] = {D[d].native, D[d].native > 1.5 ? 1.5 : 0, D[d].native > 1 ? 1 : 0};
    for (int i = 0; i < 3; i++) if (f[i] > 0) { wh[n * 2] = (int)(D[d].r.size.width * f[i] + .5) & ~1; wh[n * 2 + 1] = (int)(D[d].r.size.height * f[i] + .5) & ~1; n++; }
  }
  pthread_mutex_unlock(&dmu); return n;
}
static int moded;
/* 没人登录时才会调用：真正换显示模式，选最接近的一个。只在本进程活着时有效，进程退出系统自动还原 */
int or_fit(int d, int w, int h) {
  pthread_mutex_lock(&dmu); scan(); CGDirectDisplayID id = d >= 0 && d < nd ? D[d].id : CGMainDisplayID(); pthread_mutex_unlock(&dmu);
  CFArrayRef all = CGDisplayCopyAllDisplayModes(id, NULL); if (!all) return 0;
  CGDisplayModeRef best = NULL; double bs = 1e9;
  for (CFIndex i = 0; i < CFArrayGetCount(all); i++) {
    CGDisplayModeRef m = (CGDisplayModeRef)CFArrayGetValueAtIndex(all, i); if (!CGDisplayModeIsUsableForDesktopGUI(m)) continue;
    double mw = CGDisplayModeGetWidth(m), mh = CGDisplayModeGetHeight(m); if (mw < 800 || mh < 600) continue;
    double s = fabs(log(mw / mh / ((double)w / h))) * 3 + fabs(log(mw / w)); if (s < bs) { bs = s; best = m; }
  }
  int ok = 0; CGDisplayConfigRef c;
  if (best && CGBeginDisplayConfiguration(&c) == 0) { CGConfigureDisplayWithDisplayMode(c, id, best, NULL); ok = CGCompleteDisplayConfiguration(c, 0 /* kCGConfigureForAppOnly */) == 0; if (ok) moded = 1; }
  CFRelease(all); return ok;
}
int or_set_mode(int d, int w, int h) {
  if (!w && moded) { moded = 0; CGRestorePermanentDisplayConfiguration(); }
  (void)h; pthread_mutex_lock(&dmu);
  if (d < 0) d = 0;
  if (!w) memset(want, 0, sizeof want); else if (d < MAXD) want[d] = w;
  scan(); pthread_mutex_unlock(&dmu); return 1;
}

/* ---------- 采集 ---------- */
struct or_cap {
  int refs, dead, idx, x, w, h, gen, dirty, held_sck, sck; double chk, curAt; int seed;
  CGDirectDisplayID id;
  pthread_mutex_t mu; pthread_cond_t cv;
  SCStream *st; id out; dispatch_queue_t q; CGDisplayStreamRef ds;
  CFTypeRef fresh, held; /* CVPixelBuffer 或 IOSurface：刚到的、正在用的 */
  uint8_t *cur; int cw, chh, hx, hy; uint64_t cid; int cnew;
};
static void unref(or_cap *c) {
  if (__sync_sub_and_fetch(&c->refs, 1)) return;
  if (c->fresh) CFRelease(c->fresh);
  pthread_mutex_destroy(&c->mu); pthread_cond_destroy(&c->cv); free(c->cur); free(c);
}
static void put(or_cap *c, CFTypeRef b) {
  CFRetain(b); pthread_mutex_lock(&c->mu);
  CFTypeRef old = c->fresh; c->fresh = b; pthread_cond_signal(&c->cv); pthread_mutex_unlock(&c->mu);
  if (old) CFRelease(old);
}
static void die(or_cap *c) { pthread_mutex_lock(&c->mu); c->dead = 1; pthread_cond_signal(&c->cv); pthread_mutex_unlock(&c->mu); }

@interface ORScreenOut : NSObject { @public or_cap *c; }
@end
@implementation ORScreenOut
- (void)stream:(SCStream *)s didOutputSampleBuffer:(CMSampleBufferRef)b ofType:(long)t {
  (void)s; if (t != 0) return;
  CVPixelBufferRef p = CMSampleBufferGetImageBuffer(b); /* 画面没变的帧没有图像 */
  if (p) put(c, p);
}
- (void)stream:(SCStream *)s didStopWithError:(NSError *)e { (void)s; (void)e; die(c); }
- (void)dealloc { unref(c); [super dealloc]; }
@end

/* 取 SCDisplay；失败返回 nil（没有权限、窗口服务没准备好） */
static SCDisplay *scdisplay(CGDirectDisplayID want_id) {
  __block SCDisplay *r = nil; dispatch_semaphore_t sem = dispatch_semaphore_create(0);
  __block int gone = 0; dispatch_queue_t q = dispatch_queue_create("or.sc", NULL);
  [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES completionHandler:^(SCShareableContent *ct, NSError *e) {
    SCDisplay *f = nil;
    if (!e) for (unsigned long i = 0; i < [[ct displays] count]; i++) { SCDisplay *d = [[ct displays] objectAtIndex:i]; if ([d displayID] == want_id) f = [d retain]; }
    dispatch_sync(q, ^{ if (gone) [f release]; else r = f; });
    dispatch_semaphore_signal(sem);
  }];
  long late = dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 6LL * 1000000000));
  dispatch_sync(q, ^{ gone = 1; });
  if (!late) { dispatch_release(q); dispatch_release(sem); } /* 超时后回调仍可能用到它们，留着不放 */
  return r;
}
static int run(SCStream *st) {
  __block int ok = 0; dispatch_semaphore_t sem = dispatch_semaphore_create(0);
  int *res = calloc(1, sizeof(int)); /* 超时后回调才到也不能写栈上的变量 */
  [st startCaptureWithCompletionHandler:^(NSError *e) { *res = e ? -1 : 1; dispatch_semaphore_signal(sem); }];
  if (!dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 6LL * 1000000000))) { ok = *res == 1; free(res); dispatch_release(sem); }
  return ok;
}
static SCStreamConfiguration *config(int w, int h) {
  SCStreamConfiguration *k = [[SCStreamConfiguration alloc] init];
  [k setWidth:w]; [k setHeight:h]; [k setMinimumFrameInterval:(CMTime){1, 60, 1, 0}];
  [k setPixelFormat:BGRA]; [k setShowsCursor:NO]; [k setQueueDepth:4];
  return k;
}
static int open_sck(or_cap *c) {
  SCDisplay *d = scdisplay(c->id); if (!d) return 0;
  SCContentFilter *f = [[SCContentFilter alloc] initWithDisplay:d excludingWindows:[NSArray array]];
  SCStreamConfiguration *k = config(c->w, c->h);
  CFStringRef *srgb = dlsym(RTLD_DEFAULT, "kCGColorSpaceSRGB"); if (srgb) [k setColorSpaceName:*srgb];
  ORScreenOut *o = [[ORScreenOut alloc] init]; o->c = c; __sync_add_and_fetch(&c->refs, 1);
  c->q = dispatch_queue_create("or.cap", NULL);
  c->st = [[SCStream alloc] initWithFilter:f configuration:k delegate:o]; c->out = o;
  NSError *e = nil; int ok = c->st && [c->st addStreamOutput:o type:0 sampleHandlerQueue:c->q error:&e] && run(c->st);
  [f release]; [k release]; [d release];
  if (!ok) { [c->st release]; [o release]; dispatch_release(c->q); c->st = nil; c->out = nil; c->q = NULL; }
  return ok;
}
static int open_cgs(or_cap *c) { /* macOS 14.4 之前，登录窗口里只有这个旧接口能用。新系统可能去掉它，所以运行时再找 */
  __typeof__(&CGDisplayStreamCreateWithDispatchQueue) mk = dlsym(RTLD_DEFAULT, "CGDisplayStreamCreateWithDispatchQueue");
  __typeof__(&CGDisplayStreamStart) go = dlsym(RTLD_DEFAULT, "CGDisplayStreamStart");
  if (!mk || !go) return 0;
  c->q = dispatch_queue_create("or.cap", NULL); __sync_add_and_fetch(&c->refs, 1);
  c->ds = mk(c->id, c->w, c->h, BGRA, NULL, c->q, ^(int32_t s, uint64_t t, IOSurfaceRef f, const void *u) {
    (void)t; (void)u;
    if (s == 0 && f) put(c, f); else if (s == 3) { die(c); unref(c); } /* 3=已停止，此后不再回调 */
  });
  if (c->ds && go(c->ds) == 0) return 1;
  if (c->ds) CFRelease(c->ds);
  c->ds = NULL; dispatch_release(c->q); c->q = NULL; __sync_sub_and_fetch(&c->refs, 1); return 0;
}
int or_mac_access(int ask) {
  init(); int r = (CGPreflightScreenCaptureAccess() ? 1 : 0) | (CGPreflightPostEventAccess() ? 2 : 0);
  if (ask) { if (!(r & 1)) CGRequestScreenCaptureAccess(); if (!(r & 2)) CGRequestPostEventAccess(); }
  return r;
}
or_cap *or_cap_open(int i) {
  POOL; or_cap *c = NULL; pthread_mutex_lock(&dmu); scan();
  if (i < 0 || i >= nd) i = 0;
  if (i < nd) { c = calloc(1, sizeof *c); c->refs = 1; c->idx = i; c->id = D[i].id; c->x = i * SPAN; c->w = D[i].w; c->h = D[i].h; c->gen = gen; c->seed = -1; }
  pthread_mutex_unlock(&dmu);
  if (c) {
    pthread_mutex_init(&c->mu, NULL); pthread_cond_init(&c->cv, NULL);
    if (open_sck(c)) c->sck = 1; else if (!open_cgs(c)) { unref(c); c = NULL; }
  }
  DRAIN; return c;
}
static void drop(or_cap *c) {
  if (!c->held) return;
  if (c->sck) CVPixelBufferUnlockBaseAddress((CVPixelBufferRef)c->held, 1); else IOSurfaceUnlock((IOSurfaceRef)c->held, 1, NULL);
  CFRelease(c->held); c->held = NULL;
}
int or_cap_next(or_cap *c, int ms, const uint8_t **p, int *stride) {
  double t = now();
  if (t - c->chk > 1) { c->chk = t; pthread_mutex_lock(&dmu); scan(); if (dark) dim(); int g = gen; pthread_mutex_unlock(&dmu); if (g != c->gen) return -1; }
  pthread_mutex_lock(&c->mu);
  if (!c->fresh && !c->dead) {
    struct timeval tv; gettimeofday(&tv, NULL); int64_t us = tv.tv_usec + (int64_t)ms * 1000;
    struct timespec ts = {tv.tv_sec + us / 1000000, (us % 1000000) * 1000};
    while (!c->fresh && !c->dead && !pthread_cond_timedwait(&c->cv, &c->mu, &ts)) ;
  }
  CFTypeRef f = c->fresh; c->fresh = NULL; int dead = c->dead; pthread_mutex_unlock(&c->mu);
  if (dead) { if (f) CFRelease(f); return -1; }
  if (!f) return 0;
  drop(c); size_t w, h; void *b; int st;
  if (c->sck) {
    CVPixelBufferRef v = (CVPixelBufferRef)f; if (CVPixelBufferLockBaseAddress(v, 1)) { CFRelease(f); return 0; }
    w = CVPixelBufferGetWidth(v); h = CVPixelBufferGetHeight(v); b = CVPixelBufferGetBaseAddress(v); st = (int)CVPixelBufferGetBytesPerRow(v);
  } else {
    IOSurfaceRef v = (IOSurfaceRef)f; if (IOSurfaceLock(v, 1, NULL)) { CFRelease(f); return 0; }
    w = IOSurfaceGetWidth(v); h = IOSurfaceGetHeight(v); b = IOSurfaceGetBaseAddress(v); st = (int)IOSurfaceGetBytesPerRow(v);
  }
  c->held = f;
  if (!b || (int)w < c->w || (int)h < c->h || st < c->w * 4) return -1;
  *p = b; *stride = st; return 1;
}
void or_cap_size(or_cap *c, int *x, int *y, int *w, int *h) { *x = c->x; *y = 0; *w = c->w; *h = c->h; }
const char *or_cap_kind(or_cap *c) { return c->sck ? "sck" : "cgstream"; }
void or_cap_close(or_cap *c) {
  POOL; drop(c);
  if (c->st) { SCStream *st = c->st; id o = c->out; dispatch_queue_t q = c->q;
    [st stopCaptureWithCompletionHandler:^(NSError *e) { (void)e; dispatch_async(q, ^{ [st release]; [o release]; dispatch_release(q); }); }]; }
  if (c->ds) { __typeof__(&CGDisplayStreamStop) stop = dlsym(RTLD_DEFAULT, "CGDisplayStreamStop"); if (stop) stop(c->ds); CFRelease(c->ds); dispatch_release(c->q); }
  unref(c); DRAIN;
}

/* ---------- 光标 ---------- */
static void shape(or_cap *c) {
  static int (*seedf)(void); static dispatch_once_t o; dispatch_once(&o, ^{ seedf = dlsym(RTLD_DEFAULT, "CGSCurrentCursorSeed"); });
  double t = now(); int s = seedf ? seedf() : 0;
  if (c->cur && ((seedf && s == c->seed) || t - c->curAt < .05)) return;
  if (!c->cur && t - c->curAt < .5) return;
  c->curAt = t; c->seed = s;
  NSCursor *k = [NSCursor currentSystemCursor]; if (!k) return;
  NSImage *im = [k image]; CGSize z = [im size]; if (z.width < 1 || z.height < 1 || z.width > 256 || z.height > 256) return;
  pthread_mutex_lock(&dmu); double f = c->idx < nd ? D[c->idx].scale : 1; pthread_mutex_unlock(&dmu);
  int w = (int)(z.width * f + .5), h = (int)(z.height * f + .5);
  CGRect r = {{0, 0}, {w, h}}; CGImageRef g = [im CGImageForProposedRect:&r context:nil hints:nil]; if (!g) return;
  uint8_t *b = calloc(1, (size_t)w * h * 4); CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
  CGContextRef x = CGBitmapContextCreate(b, w, h, 8, (size_t)w * 4, cs, 1 /* 预乘，透明度在最后 */); CGColorSpaceRelease(cs);
  if (!x) { free(b); return; }
  CGContextDrawImage(x, (CGRect){{0, 0}, {w, h}}, g); CGContextRelease(x);
  uint64_t id = 1469598103934665603ull;
  for (size_t i = 0; i < (size_t)w * h * 4; i += 4) {
    int a = b[i + 3]; if (a && a < 255) for (int j = 0; j < 3; j++) { int v = b[i + j] * 255 / a; b[i + j] = v > 255 ? 255 : v; }
    uint32_t p; memcpy(&p, b + i, 4); id = (id ^ p) * 1099511628211ull;
  }
  id ^= (uint64_t)w << 32 ^ h; if (!id) id = 1;
  if (id == c->cid) { free(b); return; }
  CGPoint hs = [k hotSpot]; free(c->cur); c->cur = b; c->cw = w; c->chh = h; c->hx = (int)(hs.x * f); c->hy = (int)(hs.y * f); c->cid = id; c->cnew = 1;
}
int or_cap_cursor(or_cap *c, or_cursor *o) {
  POOL; memset(o, 0, sizeof *o); shape(c);
  CGEventRef e = CGEventCreate(NULL);
  if (e) {
    CGPoint p = CGEventGetLocation(e); CFRelease(e);
    pthread_mutex_lock(&dmu);
    if (c->idx < nd) { CGRect r = D[c->idx].r; double x = p.x - r.origin.x, y = p.y - r.origin.y;
      o->visible = x >= 0 && y >= 0 && x < r.size.width && y < r.size.height; o->x = (int)(x * D[c->idx].scale); o->y = (int)(y * D[c->idx].scale); }
    pthread_mutex_unlock(&dmu);
  }
  o->hx = c->hx; o->hy = c->hy; o->w = c->cw; o->h = c->chh; o->id = c->cid;
  int n = c->cnew; c->cnew = 0; if (n) o->rgba = c->cur;
  DRAIN; return n;
}

/* ---------- 键鼠 ---------- */
static CGEventSourceRef src(void) { static CGEventSourceRef s; static dispatch_once_t o; dispatch_once(&o, ^{ init(); s = CGEventSourceCreate(1); }); return s; }
static CGPoint at; static int btn[5], clicks, haveAt; static double clickT; static CGPoint clickP; static int clickB = -1;
static uint64_t mods; /* 当前按住的修饰键 */
static void post(CGEventRef e) { if (e) { CGEventPost(0, e); CFRelease(e); } }
static void where(void) { if (haveAt) return; CGEventRef e = CGEventCreate(NULL); if (e) { at = CGEventGetLocation(e); CFRelease(e); } haveAt = 1; }
void or_input_sync(void) {}
void or_mouse_move(int x, int y) {
  pthread_mutex_lock(&dmu); if (!nd) scan();
  int i = x / SPAN; if (i >= nd) i = 0;
  if (i < nd) { at.x = D[i].r.origin.x + (x - i * SPAN + .5) / D[i].scale; at.y = D[i].r.origin.y + (y + .5) / D[i].scale; haveAt = 1; }
  pthread_mutex_unlock(&dmu);
  uint32_t t = btn[0] ? 6 : btn[2] ? 7 : btn[1] || btn[3] || btn[4] ? 27 : 5, b = btn[0] ? 0 : btn[2] ? 1 : btn[1] ? 2 : btn[3] ? 3 : btn[4] ? 4 : 0;
  CGEventRef e = CGEventCreateMouseEvent(src(), t, at, b); if (!e) return;
  if (t != 5) CGEventSetIntegerValueField(e, 1, clicks);
  CGEventSetFlags(e, mods); post(e);
}
void or_mouse_button(int b, int down) {
  if (b < 0 || b > 4) return;
  where(); static const int num[5] = {0, 2, 1, 3, 4}; uint32_t t = b == 0 ? (down ? 1 : 2) : b == 2 ? (down ? 3 : 4) : (down ? 25 : 26);
  if (down) { /* 双击、三击要自己计数，系统不会替注入的事件判断 */
    double n = now(), dx = at.x - clickP.x, dy = at.y - clickP.y;
    clicks = b == clickB && n - clickT < .5 && dx * dx + dy * dy < 25 ? clicks % 3 + 1 : 1; clickT = n; clickP = at; clickB = b;
  }
  btn[b] = down; CGEventRef e = CGEventCreateMouseEvent(src(), t, at, num[b]); if (!e) return;
  CGEventSetIntegerValueField(e, 1, clicks); CGEventSetFlags(e, mods); post(e);
}
void or_wheel(int dx, int dy) { /* 120 为一格，折成像素滚动，触控板的惯性才连贯 */
  static double rx, ry; rx += -dx * .7; ry += dy * .7; int x = (int)rx, y = (int)ry; rx -= x; ry -= y;
  if (!x && !y) return;
  CGEventRef e = CGEventCreateScrollWheelEvent2(src(), 0, 2, y, x, 0); if (e) { CGEventSetFlags(e, mods); post(e); }
}
void or_key(int code, int down) {
  code &= 0xFF;
  static const struct { uint8_t k; uint64_t all, side; } M[] = {{0x38, 0x20000, 2}, {0x3C, 0x20000, 4}, {0x3B, 0x40000, 1}, {0x3E, 0x40000, 0x2000}, {0x3A, 0x80000, 0x20}, {0x3D, 0x80000, 0x40}, {0x37, 0x100000, 8}, {0x36, 0x100000, 0x10}};
  static uint64_t held; int mod = 0;
  for (int i = 0; i < 8; i++) if (M[i].k == code) { mod = 1; if (down) held |= 1ull << i; else held &= ~(1ull << i); }
  if (code == 0x39) { if (down) mods ^= 0x10000; return; } /* 大写锁定：只影响从这里输入的字符 */
  if (mod) { mods &= 0x10000; for (int i = 0; i < 8; i++) if (held >> i & 1) mods |= M[i].all | M[i].side; }
  CGEventRef e = CGEventCreateKeyboardEvent(src(), code, down != 0); if (!e) return;
  CGEventSetFlags(e, (CGEventGetFlags(e) & 0xA00000ull) | mods); post(e);
}
void or_text(uint32_t cp) {
  if (cp == '\r') return;
  if (cp == '\n' || cp == '\t') { or_key(cp == '\n' ? 0x24 : 0x30, 1); or_key(cp == '\n' ? 0x24 : 0x30, 0); return; }
  uint16_t s[2]; int n = 1;
  if (cp >= 0x10000) { cp -= 0x10000; s[0] = 0xD800 | cp >> 10; s[1] = 0xDC00 | (cp & 0x3FF); n = 2; } else s[0] = cp;
  for (int d = 1; d >= 0; d--) { CGEventRef e = CGEventCreateKeyboardEvent(src(), 0, d); if (!e) return; CGEventSetFlags(e, 0); CGEventKeyboardSetUnicodeString(e, n, s); post(e); }
  usleep(1500); /* 太快会丢字 */
}
int or_focus_pid(void) { POOL; init(); int p = [[[NSWorkspace sharedWorkspace] frontmostApplication] processIdentifier]; DRAIN; return p; }
int or_mac_locked(void) {
  POOL; NSDictionary *d = (NSDictionary *)CGSessionCopyCurrentDictionary();
  int r = d ? [[d objectForKey:NS("CGSSessionScreenIsLocked")] boolValue] : 0; [d release]; DRAIN; return r;
}
/* ---------- 隐私屏：把显示器的亮度曲线压到全黑，采集到的画面不受影响。进程退出时系统自动还原 ---------- */
static int dim(void) { /* 显示器唤醒、插拔后会还原，所以采集期间每秒再压一次 */
  int ok = nd > 0;
  for (int i = 0; i < nd; i++) {
    float v[9]; for (int k = 0; k < 9; k++) v[k] = 1;
    if (CGGetDisplayTransferByFormula(D[i].id, v, v + 1, v + 2, v + 3, v + 4, v + 5, v + 6, v + 7, v + 8) == 0 && v[1] < .01f && v[4] < .01f && v[7] < .01f) continue;
    if (CGSetDisplayTransferByFormula(D[i].id, 0, 0, 1, 0, 0, 1, 0, 0, 1)) { ok = 0; continue; }
    if (CGGetDisplayTransferByFormula(D[i].id, v, v + 1, v + 2, v + 3, v + 4, v + 5, v + 6, v + 7, v + 8) || v[1] > .01f || v[4] > .01f || v[7] > .01f) ok = 0; /* 有的外接屏、投屏不听 */
  }
  return ok;
}
int or_privacy(int on) {
  pthread_mutex_lock(&dmu); scan(); int ok = 1;
  if (on) { ok = dim(); dark = ok; }
  if (!on || !ok) { dark = 0; CGDisplayRestoreColorSyncSettings(); }
  pthread_mutex_unlock(&dmu); return ok;
}

/* ---------- 屏蔽本机键鼠：在最前面截住来自硬件的事件，程序发出的（包括我们自己的）照常通过。进程退出时系统自动撤掉 ---------- */
static pthread_mutex_t bmu = PTHREAD_MUTEX_INITIALIZER; static CFMachPortRef tap; static CFRunLoopRef tapl; static dispatch_semaphore_t tapup, tapdn;
static CGEventRef onev(void *p, uint32_t t, CGEventRef e, void *u) {
  (void)p; (void)u;
  if (t >= 0xFFFFFFFEu) { if (tap) CGEventTapEnable(tap, true); return e; } /* 系统嫌慢或被用户打断时会停掉它 */
  return CGEventGetIntegerValueField(e, 41 /* 发出事件的进程，硬件是 0 */) ? e : NULL;
}
static void *tapthr(void *a) {
  (void)a; POOL; tap = CGEventTapCreate(0, 0, 0, ~0ull, onev, NULL); if (!tap) tap = CGEventTapCreate(1, 0, 0, ~0ull, onev, NULL);
  if (!tap) { dispatch_semaphore_signal(tapup); DRAIN; return NULL; }
  CFRunLoopSourceRef s = CFMachPortCreateRunLoopSource(NULL, tap, 0); tapl = CFRunLoopGetCurrent(); CFRunLoopAddSource(tapl, s, kCFRunLoopDefaultMode); CGEventTapEnable(tap, true); dispatch_semaphore_signal(tapup);
  while (CFRunLoopRunInMode(kCFRunLoopDefaultMode, 3600, 0) == 3 /* 到时间 */) ;
  CGEventTapEnable(tap, false); CFMachPortInvalidate(tap); CFRelease(s); CFRelease(tap); tap = NULL; tapl = NULL; dispatch_semaphore_signal(tapdn); DRAIN; return NULL;
}
int or_block_input(int on) {
  init(); pthread_mutex_lock(&bmu); if (!tapup) { tapup = dispatch_semaphore_create(0); tapdn = dispatch_semaphore_create(0); }
  int ok = 1;
  if (on && !tapl) { pthread_t t; if (pthread_create(&t, NULL, tapthr, NULL)) ok = 0; else { pthread_detach(t); dispatch_semaphore_wait(tapup, DISPATCH_TIME_FOREVER); ok = tapl != NULL; } }
  else if (!on && tapl) { while (tapl) { CFRunLoopStop(tapl); if (!dispatch_semaphore_wait(tapdn, dispatch_time(DISPATCH_TIME_NOW, 200000000))) break; } } /* 循环还没跑起来时停不住，再停一次 */
  pthread_mutex_unlock(&bmu); return ok;
}

/* ---------- 标注：每块屏一个透明、鼠标能穿过的置顶窗口。窗口只能在主线程上建 ---------- */
static volatile int looping;
void or_loop(void) { looping = 1; while (looping) { POOL; if (CFRunLoopRunInMode(kCFRunLoopDefaultMode, 1, 0) == 1 /* 没有东西可等 */) usleep(100000); DRAIN; } }
void or_loop_stop(void) { looping = 0; }
static struct { NSWindow *w; CAShapeLayer *root, *cur; CGPathRef p; uint32_t c; int wd, n; } PN[MAXD]; /* 只在主线程上用 */
static void penwin(int i, CGRect r) {
  init(); CGRect m = CGDisplayBounds(CGMainDisplayID()); r.origin.y = m.origin.y + m.size.height - r.origin.y - r.size.height; /* 窗口坐标从主屏左下角往上算 */
  NSWindow *w = [(NSWindow *)[(id)objc_getClass("NSWindow") alloc] initWithContentRect:r styleMask:0 backing:2 defer:NO]; if (!w) return;
  [w setReleasedWhenClosed:NO]; [w setOpaque:NO]; [w setHasShadow:NO]; [w setIgnoresMouseEvents:YES]; [w setBackgroundColor:[(id)objc_getClass("NSColor") clearColor]];
  [w setLevel:1500]; [w setCollectionBehavior:1 | 16 | 64 | 256 /* 所有桌面、全屏程序上面都显示 */]; [w setCanBecomeVisibleWithoutLogin:YES];
  NSView *v = [w contentView]; [v setWantsLayer:YES]; PN[i].w = w; PN[i].root = [v layer]; [w orderFrontRegardless];
}
void or_pen(int x0, int y0, int x1, int y1, uint32_t c, int wd) {
  if (!looping) return;
  int i = x0 / SPAN; pthread_mutex_lock(&dmu); if (i < 0 || i >= nd) { pthread_mutex_unlock(&dmu); return; }
  CGRect r = D[i].r; double s = D[i].scale; pthread_mutex_unlock(&dmu);
  double ax = (x0 - i * SPAN) / s, ay = r.size.height - y0 / s, bx = (x1 - i * SPAN) / s, by = r.size.height - y1 / s;
  dispatch_async(dispatch_get_main_queue(), ^{
    POOL; id ca = (id)objc_getClass("CATransaction"); [ca begin]; [ca setDisableActions:YES];
    if (!PN[i].w) penwin(i, r);
    if (PN[i].w) {
      if (!PN[i].cur || PN[i].c != c || PN[i].wd != wd || PN[i].n > 300) { /* 同色同粗的画在一层里，太长了换一层 */
        CAShapeLayer *l = [(id)objc_getClass("CAShapeLayer") layer]; CGColorRef k = CGColorCreateGenericRGB((c >> 16 & 255) / 255., (c >> 8 & 255) / 255., (c & 255) / 255., 1);
        [l setStrokeColor:k]; [l setFillColor:NULL]; [l setLineWidth:wd / s]; [l setLineCap:NS("round")]; [l setLineJoin:NS("round")]; CGColorRelease(k);
        [PN[i].root addSublayer:l]; PN[i].cur = l; PN[i].c = c; PN[i].wd = wd; PN[i].n = 0; if (PN[i].p) CGPathRelease(PN[i].p); PN[i].p = CGPathCreateMutable();
      }
      CGPathMoveToPoint(PN[i].p, NULL, ax, ay); CGPathAddLineToPoint(PN[i].p, NULL, bx, by); PN[i].n++;
      CGPathRef q = CGPathCreateMutableCopy(PN[i].p); [PN[i].cur setPath:q]; CGPathRelease(q);
    }
    [ca commit]; [ca flush]; DRAIN;
  });
}
void or_pen_clear(void) {
  if (looping) dispatch_async(dispatch_get_main_queue(), ^{ POOL;
    for (int i = 0; i < MAXD; i++) if (PN[i].w) { [PN[i].w orderOut:nil]; [PN[i].w close]; [PN[i].w release]; if (PN[i].p) CGPathRelease(PN[i].p); memset(&PN[i], 0, sizeof PN[i]); }
    DRAIN; });
}

/* ---------- 剪贴板 ---------- */
static char *cdup(NSString *s) { const char *u = [s UTF8String]; return u ? strdup(u) : NULL; }
long or_pb_count(void) { POOL; init(); long n = [[NSPasteboard generalPasteboard] changeCount]; DRAIN; return n; }
char *or_pb_text(void) { POOL; char *r = cdup([[NSPasteboard generalPasteboard] stringForType:NS("public.utf8-plain-text")]); DRAIN; return r; }
void or_pb_set_text(const char *s) { POOL; NSPasteboard *p = [NSPasteboard generalPasteboard]; [p clearContents]; NSString *n = NS(s); if (n) [p setString:n forType:NS("public.utf8-plain-text")]; DRAIN; }
char *or_pb_files(void) { /* 每行一个路径；文件名里有换行的跳过 */
  POOL; NSArray *a = [[NSPasteboard generalPasteboard] pasteboardItems]; char *r = NULL; size_t n = 0;
  for (unsigned long i = 0; a && i < [a count] && i < 200; i++) {
    NSString *s = [[a objectAtIndex:i] stringForType:NS("public.file-url")]; if (!s) continue;
    const char *u = [[[NSURL URLWithString:s] path] UTF8String]; if (!u || strchr(u, '\n')) continue;
    size_t l = strlen(u); r = realloc(r, n + l + 2); memcpy(r + n, u, l); n += l; r[n++] = '\n'; r[n] = 0;
  }
  DRAIN; return r;
}
void or_pb_set_files(const char *s) {
  POOL; NSMutableArray *a = [[[NSMutableArray alloc] init] autorelease]; char *d = strdup(s), *t = NULL;
  for (char *l = strtok_r(d, "\n", &t); l; l = strtok_r(NULL, "\n", &t)) { NSString *p = NS(l); if (p) [a addObject:[NSURL fileURLWithPath:p]]; }
  free(d); NSPasteboard *p = [NSPasteboard generalPasteboard]; [p clearContents]; [p writeObjects:a]; DRAIN;
}
void *or_pb_image(int *n) {
  POOL; NSPasteboard *p = [NSPasteboard generalPasteboard]; NSData *d = [p dataForType:NS("public.png")]; void *r = NULL; *n = 0;
  if (!d && (d = [p dataForType:NS("public.tiff")])) d = [[NSBitmapImageRep imageRepWithData:d] representationUsingType:4 properties:nil];
  if (d && [d length] && [d length] < 64 << 20) { *n = (int)[d length]; r = malloc(*n); memcpy(r, [d bytes], *n); }
  DRAIN; return r;
}
void or_pb_set_image(const void *b, int n) { POOL; NSPasteboard *p = [NSPasteboard generalPasteboard]; [p clearContents]; [p setData:[NSData dataWithBytes:b length:n] forType:NS("public.png")]; DRAIN; }

/* ---------- 声音：系统正在播放的声音也由 ScreenCaptureKit 给出，不需要装虚拟声卡 ---------- */
#define RING (48000 * 2) /* 1 秒，双声道 */
struct or_snd { int refs, dead; pthread_mutex_t mu; pthread_cond_t cv; int16_t b[RING]; int r, n; SCStream *st; id out; dispatch_queue_t q; };
static void sunref(or_snd *s) { if (!__sync_sub_and_fetch(&s->refs, 1)) { pthread_mutex_destroy(&s->mu); pthread_cond_destroy(&s->cv); free(s); } }
static inline int16_t s16(float f) { f *= 32767; return f > 32767 ? 32767 : f < -32768 ? -32768 : (int16_t)f; }
@interface ORSoundOut : NSObject { @public or_snd *s; }
@end
@implementation ORSoundOut
- (void)stream:(SCStream *)st didOutputSampleBuffer:(CMSampleBufferRef)b ofType:(long)t {
  (void)st; if (t != 1) return;
  AudioBufferList8 l; CMBlockBufferRef k = NULL; memset(&l, 0, sizeof l);
  size_t z = 0; CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer(b, &z, NULL, 0, NULL, NULL, 0, NULL);
  if (!z || z > sizeof l || CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer(b, NULL, &l, z, NULL, NULL, 0, &k)) return; /* 大小必须刚好，给大了会报错 */
  if (l.n && l.b[0].data) {
    int two = l.n > 1, ch = two ? 1 : l.b[0].channels ? (int)l.b[0].channels : 1, n = (int)(l.b[0].bytes / 4) / ch; const float *a = l.b[0].data, *c = two ? l.b[1].data : a + (ch > 1);
    pthread_mutex_lock(&s->mu);
    for (int i = 0; i < n; i++) { if (s->n + 2 > RING) { s->r = (s->r + 2) % RING; s->n -= 2; } int w = (s->r + s->n) % RING; s->b[w] = s16(a[i * ch]); s->b[w + 1] = s16(c[i * ch]); s->n += 2; }
    pthread_cond_signal(&s->cv); pthread_mutex_unlock(&s->mu);
  }
  if (k) CFRelease(k);
}
- (void)stream:(SCStream *)st didStopWithError:(NSError *)e { (void)st; (void)e; pthread_mutex_lock(&s->mu); s->dead = 1; pthread_cond_signal(&s->cv); pthread_mutex_unlock(&s->mu); }
- (void)dealloc { sunref(s); [super dealloc]; }
@end
or_snd *or_snd_open(void) {
  POOL; init(); or_snd *s = NULL; SCDisplay *d = scdisplay(CGMainDisplayID());
  if (d) {
    s = calloc(1, sizeof *s); s->refs = 2; pthread_mutex_init(&s->mu, NULL); pthread_cond_init(&s->cv, NULL);
    SCContentFilter *f = [[SCContentFilter alloc] initWithDisplay:d excludingWindows:[NSArray array]];
    SCStreamConfiguration *k = config(16, 16); [k setMinimumFrameInterval:(CMTime){1, 1, 1, 0}]; /* 画面用不到，给最小的 */
    [k setCapturesAudio:YES]; [k setExcludesCurrentProcessAudio:YES]; [k setSampleRate:48000]; [k setChannelCount:2];
    ORSoundOut *o = [[ORSoundOut alloc] init]; o->s = s; s->out = o; s->q = dispatch_queue_create("or.snd", NULL);
    s->st = [[SCStream alloc] initWithFilter:f configuration:k delegate:o]; NSError *e = nil;
    if (!s->st || ![s->st addStreamOutput:o type:1 sampleHandlerQueue:s->q error:&e] || !run(s->st)) { [s->st release]; [o release]; dispatch_release(s->q); sunref(s); s = NULL; }
    [f release]; [k release]; [d release];
  }
  DRAIN; return s;
}
int or_snd_read(or_snd *s, int16_t *p, int n) { /* 半秒没有声音就补静音，好让上层检查是否该停 */
  struct timeval tv; gettimeofday(&tv, NULL); int64_t us = tv.tv_usec + 500000; struct timespec ts = {tv.tv_sec + us / 1000000, (us % 1000000) * 1000};
  pthread_mutex_lock(&s->mu);
  while (s->n < n && !s->dead && !pthread_cond_timedwait(&s->cv, &s->mu, &ts)) ;
  int ok = !s->dead, k = s->n < n ? s->n : n;
  for (int i = 0; i < k; i++) p[i] = s->b[(s->r + i) % RING];
  s->r = (s->r + k) % RING; s->n -= k; pthread_mutex_unlock(&s->mu);
  memset(p + k, 0, (size_t)(n - k) * 2); return ok;
}
void or_snd_close(or_snd *s) {
  POOL; SCStream *st = s->st; id o = s->out; dispatch_queue_t q = s->q;
  [st stopCaptureWithCompletionHandler:^(NSError *e) { (void)e; dispatch_async(q, ^{ [st release]; [o release]; dispatch_release(q); }); }];
  sunref(s); DRAIN;
}

/* macOS 没有触摸屏的概念：直接触控由控制台换成点按和触控板式的滚动 */
int or_touch_open(void) { return 0; }
int or_touch(const int *p, int n) { (void)p; (void)n; return 0; }
void or_touch_close(void) {}

int or_text_focus(void) { POOL; /* 用到的都在「辅助功能」权限里，远程操作本来就要它 */
  static CFTypeRef (*sys)(void); static int (*get)(CFTypeRef, CFStringRef, CFTypeRef *); static int (*lim)(CFTypeRef, float); static dispatch_once_t o;
  dispatch_once(&o, ^{ void *h = dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", RTLD_LAZY); if (h) { sys = dlsym(h, "AXUIElementCreateSystemWide"); get = dlsym(h, "AXUIElementCopyAttributeValue"); lim = dlsym(h, "AXUIElementSetMessagingTimeout"); } });
  if (!sys || !get || !lim) return -1;
  CFTypeRef s = sys(), e = NULL, r = NULL; int ok = -1; if (!s) return -1; lim(s, .4f);
  if (!get(s, (CFStringRef)NS("AXFocusedUIElement"), &e) && e) {
    if (!get(e, (CFStringRef)NS("AXRole"), &r) && r) { ok = CFEqual(r, (CFStringRef)NS("AXTextField")) || CFEqual(r, (CFStringRef)NS("AXTextArea")) || CFEqual(r, (CFStringRef)NS("AXComboBox")); CFRelease(r); }
    CFRelease(e); }
  CFRelease(s); return ok;
}

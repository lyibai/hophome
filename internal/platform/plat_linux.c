
#include "plat.h"
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/extensions/XShm.h>
#include <X11/extensions/shape.h>
#include <pthread.h>
#include <X11/extensions/XTest.h>
#include <X11/extensions/Xfixes.h>
#include <X11/extensions/Xdamage.h>
#include <X11/extensions/Xrandr.h>
#include <X11/keysym.h>
#include <X11/Xatom.h>
#include <X11/extensions/XInput2.h>
#include <dlfcn.h>
#include <fcntl.h>
#include <linux/uinput.h>
#include <sys/ioctl.h>
#include <sys/ipc.h>
#include <sys/shm.h>
#include <poll.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include <unistd.h>

struct or_cap { Display *d; Window root; int x, y, w, h, rw, rh, shm, dmg_ev, rr_ev, dirty; XShmSegmentInfo si; XImage *im; Damage dmg; uint8_t *rgba; unsigned long serial; };
static Display *fitd; static int xbad; /* 出错处理是全进程共用的，只认切换分辨率那条连接上的错 */
static int xerr(Display *d, XErrorEvent *e) { (void)e; if (d == fitd) xbad = 1; return 0; }

/* 没有窗口管理器的虚拟屏幕：把键盘焦点交给最上层的可见窗口 */
void or_focus(void) {
  Display *d = XOpenDisplay(NULL); if (!d) return; XSetErrorHandler(xerr);
  Window r, p, *k = NULL, f = 0; unsigned n = 0; int rv; XGetInputFocus(d, &f, &rv);
  if (XQueryTree(d, DefaultRootWindow(d), &r, &p, &k, &n)) for (int i = (int)n - 1; i >= 0; i--) {
    XWindowAttributes a; if (!XGetWindowAttributes(d, k[i], &a) || a.map_state != IsViewable || a.class == InputOnly || a.width < 80 || a.height < 40) continue;
    if (f != k[i]) XSetInputFocus(d, k[i], RevertToPointerRoot, CurrentTime);
    break;
  }
  if (k) XFree(k); XCloseDisplay(d);
}

/* 没有窗口管理器的虚拟屏幕：屏幕大小变了，把原来占满屏幕的窗口也调成一样大 */
void or_fill(void) {
  Display *d = XOpenDisplay(NULL); if (!d) return; XSetErrorHandler(xerr); static int lw, lh;
  int s = DefaultScreen(d), W = DisplayWidth(d, s), H = DisplayHeight(d, s); Window r, p, *k = NULL; unsigned n = 0;
  if ((lw != W || lh != H) && XQueryTree(d, DefaultRootWindow(d), &r, &p, &k, &n)) for (unsigned i = 0; i < n; i++) {
    XWindowAttributes a; if (!XGetWindowAttributes(d, k[i], &a) || a.map_state != IsViewable || a.class == InputOnly || a.x > 0 || a.y > 0 || a.width < (lw ? lw : W) * 9 / 10 || a.height < (lh ? lh : H) * 9 / 10) continue;
    XMoveResizeWindow(d, k[i], 0, 0, W, H);
  }
  lw = W; lh = H; if (k) XFree(k); XCloseDisplay(d);
}

/* 剪贴板换了主人就算变了：再次复制同样的内容也能知道 */
void *or_clip_open(void) {
  Display *d = XOpenDisplay(NULL); int ev, er; if (!d) return NULL; XSetErrorHandler(xerr);
  if (!XFixesQueryExtension(d, &ev, &er)) { XCloseDisplay(d); return NULL; }
  XFixesSelectSelectionInput(d, DefaultRootWindow(d), XInternAtom(d, "CLIPBOARD", False), XFixesSetSelectionOwnerNotifyMask); XSync(d, False); return d;
}
int or_clip_changed(void *p) { Display *d = p; int n = 0; XEvent e; while (XPending(d)) { XNextEvent(d, &e); n = 1; } return n; }
void or_clip_close(void *p) { XCloseDisplay(p); }

int or_displays(int *o, int max) {
  Display *d = XOpenDisplay(NULL); if (!d) return 0;
  int n = 0; XRRMonitorInfo *m = XRRGetMonitors(d, DefaultRootWindow(d), True, &n);
  if (n > max) n = max;
  for (int i = 0; i < n; i++) { o[i*4] = m[i].x; o[i*4+1] = m[i].y; o[i*4+2] = m[i].width; o[i*4+3] = m[i].height; }
  if (m) XRRFreeMonitors(m);
  if (n <= 0) { o[0] = o[1] = 0; o[2] = DisplayWidth(d, DefaultScreen(d)); o[3] = DisplayHeight(d, DefaultScreen(d)); n = 1; }
  XCloseDisplay(d); return n;
}

or_cap *or_cap_open(int disp) {
  int g[64]; int n = or_displays(g, 16); if (n <= 0) return NULL; int all = disp == -1; if (disp < 0 || disp >= n) disp = 0;
  XSetErrorHandler(xerr);
  or_cap *c = calloc(1, sizeof *c); c->d = XOpenDisplay(NULL); if (!c->d) { free(c); return NULL; }
  c->root = DefaultRootWindow(c->d); c->x = g[disp*4]; c->y = g[disp*4+1]; c->w = g[disp*4+2]; c->h = g[disp*4+3];
  int s = DefaultScreen(c->d); c->rw = DisplayWidth(c->d, s); c->rh = DisplayHeight(c->d, s);
  if (all) { c->x = c->y = 0; c->w = c->rw; c->h = c->rh; }
  c->im = XShmCreateImage(c->d, DefaultVisual(c->d, s), DefaultDepth(c->d, s), ZPixmap, NULL, &c->si, c->w, c->h);
  if (c->im) {
    c->si.shmid = shmget(IPC_PRIVATE, (size_t)c->im->bytes_per_line * c->h, IPC_CREAT | 0600);
    if (c->si.shmid >= 0) { c->si.shmaddr = c->im->data = shmat(c->si.shmid, 0, 0); c->si.readOnly = False; c->shm = XShmAttach(c->d, &c->si); XSync(c->d, False); shmctl(c->si.shmid, IPC_RMID, 0); }
  }
  if (!c->shm || c->im->bits_per_pixel != 32) { or_cap_close(c); return NULL; }
  int e; if (XDamageQueryExtension(c->d, &c->dmg_ev, &e)) c->dmg = XDamageCreate(c->d, c->root, XDamageReportNonEmpty); else c->dmg_ev = -1000;
  if (XRRQueryExtension(c->d, &c->rr_ev, &e)) XRRSelectInput(c->d, c->root, RRScreenChangeNotifyMask); else c->rr_ev = -1000;
  XFixesQueryExtension(c->d, &e, &e);
  c->dirty = 1; return c;
}

int or_cap_next(or_cap *c, int ms, const uint8_t **p, int *st) {
  if (!c->dirty && !XPending(c->d)) { struct pollfd f = { ConnectionNumber(c->d), POLLIN, 0 }; XFlush(c->d); poll(&f, 1, ms); }
  while (XPending(c->d)) { XEvent ev; XNextEvent(c->d, &ev); if (ev.type == c->rr_ev + RRScreenChangeNotify) return -1; if (ev.type == c->dmg_ev + XDamageNotify) c->dirty = 1; }
  if (c->dmg_ev < 0) c->dirty = 1;
  if (!c->dirty) return 0;
  if (c->dmg) XDamageSubtract(c->d, c->dmg, None, None);
  c->dirty = 0;
  if (!XShmGetImage(c->d, c->root, c->im, c->x, c->y, AllPlanes)) return -1;
  *p = (const uint8_t *)c->im->data; *st = c->im->bytes_per_line; return 1;
}
void or_cap_size(or_cap *c, int *x, int *y, int *w, int *h) { *x = c->x; *y = c->y; *w = c->w; *h = c->h; }
const char *or_cap_kind(or_cap *c) { (void)c; return "x11"; }

int or_cap_cursor(or_cap *c, or_cursor *o) {
  XFixesCursorImage *i = XFixesGetCursorImage(c->d); if (!i) return 0;
  o->x = i->x - c->x; o->y = i->y - c->y; o->visible = 1; o->hx = i->xhot; o->hy = i->yhot; o->w = i->width; o->h = i->height; o->id = i->cursor_serial;
  int ch = c->serial != i->cursor_serial || !c->rgba;
  if (ch) {
    c->serial = i->cursor_serial; free(c->rgba); c->rgba = malloc((size_t)i->width * i->height * 4 + 4);
    for (int k = 0; k < i->width * i->height; k++) {
      unsigned long v = i->pixels[k]; int a = (v >> 24) & 255, r = (v >> 16) & 255, g = (v >> 8) & 255, b = v & 255;
      if (a) { r = r * 255 / a; g = g * 255 / a; b = b * 255 / a; }
      c->rgba[k*4] = r > 255 ? 255 : r; c->rgba[k*4+1] = g > 255 ? 255 : g; c->rgba[k*4+2] = b > 255 ? 255 : b; c->rgba[k*4+3] = a;
    }
  }
  o->rgba = c->rgba; XFree(i); return ch;
}
void or_cap_close(or_cap *c) {
  if (!c) return;
  if (c->dmg) XDamageDestroy(c->d, c->dmg);
  if (c->shm) XShmDetach(c->d, &c->si);
  if (c->si.shmaddr) shmdt(c->si.shmaddr);
  if (c->im) { c->im->data = NULL; XDestroyImage(c->im); }
  XCloseDisplay(c->d); free(c->rgba); free(c);
}

static Display *id;
static Display *in(void) { if (!id) { id = XOpenDisplay(NULL); if (id) { XSetErrorHandler(xerr); XTestGrabControl(id, True); } } return id; }
void or_input_sync(void) {}
int or_focus_pid(void) {
  Display *d = XOpenDisplay(NULL); if (!d) return 0; /* 单独的连接，不和输入线程抢 */
  XSetErrorHandler(xerr); Atom a = XInternAtom(d, "_NET_WM_PID", False); Window w = 0; int rv, pid = 0; XGetInputFocus(d, &w, &rv);
  for (int i = 0; i < 16 && w > 1 && !pid; i++) {
    Atom t; int f; unsigned long n = 0, l; unsigned char *b = NULL;
    if (XGetWindowProperty(d, w, a, 0, 1, False, XA_CARDINAL, &t, &f, &n, &l, &b) == Success && n && f == 32) pid = (int)*(long *)b;
    if (b) XFree(b);
    Window r = 0, p = 0, *c = NULL; unsigned k; if (!XQueryTree(d, w, &r, &p, &c, &k)) break;
    if (c) XFree(c);
    w = p;
  }
  XCloseDisplay(d); return pid;
}
void or_mouse_move(int x, int y) { if (in()) { XTestFakeMotionEvent(id, -1, x, y, 0); XFlush(id); } }
void or_mouse_button(int b, int dn) { static const int m[] = {1, 2, 3, 8, 9}; if (b < 0 || b > 4 || !in()) return; XTestFakeButtonEvent(id, m[b], dn, 0); XFlush(id); }
void or_wheel(int dx, int dy) {
  if (!in()) return;
  static int ax, ay; ax += dx; ay += dy;
  while (ay >= 60) { XTestFakeButtonEvent(id, 4, 1, 0); XTestFakeButtonEvent(id, 4, 0, 0); ay -= 120; }
  while (ay <= -60) { XTestFakeButtonEvent(id, 5, 1, 0); XTestFakeButtonEvent(id, 5, 0, 0); ay += 120; }
  while (ax >= 60) { XTestFakeButtonEvent(id, 7, 1, 0); XTestFakeButtonEvent(id, 7, 0, 0); ax -= 120; }
  while (ax <= -60) { XTestFakeButtonEvent(id, 6, 1, 0); XTestFakeButtonEvent(id, 6, 0, 0); ax += 120; }
  XFlush(id);
}
void or_key(int code, int dn) { if (code > 0 && code < 248 && in()) { XTestFakeKeyEvent(id, code + 8, dn, 0); XFlush(id); } }
void or_text(uint32_t cp) {
  if (!in()) return;
  /* 借一个空闲键码临时绑定该字符；轮换使用避免应用读到旧映射 */
  static int kc[8], nk = -1, pos;
  if (nk < 0) {
    nk = 0; int lo, hi, per; XDisplayKeycodes(id, &lo, &hi); KeySym *m = XGetKeyboardMapping(id, lo, hi - lo + 1, &per);
    for (int k = hi; k >= lo && nk < 8; k--) { int used = 0; for (int j = 0; j < per; j++) if (m[(k - lo) * per + j]) used = 1; if (!used) kc[nk++] = k; }
    XFree(m);
  }
  if (!nk) return;
  KeySym ks = cp == '\n' ? XK_Return : cp == '\t' ? XK_Tab : cp < 0x100 ? cp : 0x01000000 | cp;
  int k = kc[pos++ % nk]; KeySym two[2] = {ks, ks};
  XChangeKeyboardMapping(id, k, 2, two, 1); XSync(id, False); usleep(12000);
  XTestFakeKeyEvent(id, k, 1, 0); XTestFakeKeyEvent(id, k, 0, 0); XSync(id, False); usleep(3000);
}

int or_modes(int disp, int *o, int max) {
  (void)disp; Display *d = XOpenDisplay(NULL); if (!d) return 0;
  int k = 0, n = 0; XRRScreenConfiguration *c = XRRGetScreenInfo(d, DefaultRootWindow(d));
  if (c) { XRRScreenSize *s = XRRConfigSizes(c, &k); for (int i = 0; i < k && n < max; i++) if (s[i].width >= 800 && s[i].height >= 600) { o[n*2] = s[i].width; o[n*2+1] = s[i].height; n++; } XRRFreeScreenConfigInfo(c); }
  XCloseDisplay(d); return n;
}
static int ow, oh; /* 切换前的分辨率 */
/* 用 RandR 加一个正好这么大的模式。虚拟机、虚拟显卡、虚拟屏幕都可以；接着真显示器时多半会被拒绝 */
int or_fit(int disp, int w, int h) {
  (void)disp; w &= ~7; h &= ~1; Display *d = XOpenDisplay(NULL); if (!d) return 0;
  Window root = DefaultRootWindow(d); XRRScreenResources *r = XRRGetScreenResources(d, root); int ok = 0, scr = DefaultScreen(d); xbad = 0; fitd = d; XSetErrorHandler(xerr);
  RROutput out = 0; XRROutputInfo *oi = NULL; int on = 0;
  for (int i = 0; r && i < r->noutput; i++) { XRROutputInfo *x = XRRGetOutputInfo(d, r, r->outputs[i]); if (!x) continue; if (x->crtc) { on++; if (!oi) { oi = x; out = r->outputs[i]; continue; } } XRRFreeOutputInfo(x); }
  int cw = DisplayWidth(d, scr), ch = DisplayHeight(d, scr), minw = 0, minh = 0, maxw = 0, maxh = 0; XRRGetScreenSizeRange(d, root, &minw, &minh, &maxw, &maxh);
  if (cw == w && ch == h) ok = 1;
  else if (on == 1 && w >= minw && h >= minh && w <= maxw && h <= maxh) { /* 接着多块屏时不动布局 */
    RRMode m = 0; char nm[32]; int nl = snprintf(nm, sizeof nm, "OR-%dx%d", w, h);
    for (int i = 0; i < oi->nmode && !m; i++) for (int j = 0; j < r->nmode; j++) if (r->modes[j].id == oi->modes[i] && (int)r->modes[j].width == w && (int)r->modes[j].height == h) m = oi->modes[i];
    if (!m) {
      for (int j = 0; j < r->nmode && !m; j++) if ((int)r->modes[j].nameLength == nl && !memcmp(r->modes[j].name, nm, nl)) m = r->modes[j].id;
      if (!m) { /* CVT 缩减消隐，60 Hz */
        XRRModeInfo x; memset(&x, 0, sizeof x); double hp = (1e6 / 60 - 460) / h; int vb = (int)(460 / hp) + 1; if (vb < 13) vb = 13;
        x.width = w; x.height = h; x.hSyncStart = w + 48; x.hSyncEnd = w + 80; x.hTotal = w + 160; x.vSyncStart = h + 3; x.vSyncEnd = h + 9; x.vTotal = h + vb; x.dotClock = 60UL * x.hTotal * x.vTotal; x.modeFlags = RR_HSyncPositive | RR_VSyncNegative; x.name = nm; x.nameLength = nl;
        m = XRRCreateMode(d, root, &x); XSync(d, False);
      }
      if (m && !xbad) { XRRAddOutputMode(d, out, m); XSync(d, False); }
    }
       XRRCrtcInfo *ci = XRRGetCrtcInfo(d, r, oi->crtc);
    if (m && !xbad && ci) {
      int mmw = DisplayWidthMM(d, scr) * w / cw, mmh = DisplayHeightMM(d, scr) * h / ch; if (mmw < 1) mmw = 1; if (mmh < 1) mmh = 1;
      XGrabServer(d);
      int bw = w > cw ? w : cw, bh = h > ch ? h : ch; if (bw != cw || bh != ch) XRRSetScreenSize(d, root, bw, bh, mmw, mmh); /* 先放大画布再换模式，最后收到正好 */
      ok = XRRSetCrtcConfig(d, r, oi->crtc, CurrentTime, 0, 0, m, ci->rotation, &out, 1) == RRSetConfigSuccess; XSync(d, False);
      if (xbad) ok = 0;
      if (ok) { if (bw != w || bh != h) XRRSetScreenSize(d, root, w, h, mmw, mmh); }
      else { XRRSetCrtcConfig(d, r, oi->crtc, CurrentTime, ci->x, ci->y, ci->mode, ci->rotation, ci->outputs, ci->noutput); if (bw != cw || bh != ch) XRRSetScreenSize(d, root, cw, ch, DisplayWidthMM(d, scr), DisplayHeightMM(d, scr)); }
      XUngrabServer(d); XSync(d, False);
      if (ok && !ow) { ow = cw; oh = ch; }
    }
    if (ci) XRRFreeCrtcInfo(ci);
  }
  if (oi) { /* 清掉以前加的，只留正在用的 */
    for (int j = 0; j < r->nmode; j++) if (r->modes[j].nameLength > 3 && !memcmp(r->modes[j].name, "OR-", 3) && ((int)r->modes[j].width != w || (int)r->modes[j].height != h)) { XRRDeleteOutputMode(d, out, r->modes[j].id); XRRDestroyMode(d, r->modes[j].id); }
    XRRFreeOutputInfo(oi);
  }
  if (r) XRRFreeScreenResources(r);
  XSync(d, False); fitd = NULL; XCloseDisplay(d); return ok;
}
int or_set_mode(int disp, int w, int h) {
  (void)disp; int back = !w; if (back) { if (!ow) return 1; w = ow; h = oh; ow = 0; }
  Display *d = XOpenDisplay(NULL); if (!d) return 0;
  XSetErrorHandler(xerr); int k = 0, ok = 0; XRRScreenConfiguration *c = XRRGetScreenInfo(d, DefaultRootWindow(d));
  if (c) {
    XRRScreenSize *s = XRRConfigSizes(c, &k); Rotation r; int cur = XRRConfigCurrentConfiguration(c, &r);
    for (int i = 0; i < k; i++) if (s[i].width == w && s[i].height == h) { if (!back && !ow && cur < k && cur != i) { ow = s[cur].width; oh = s[cur].height; } ok = XRRSetScreenConfig(d, c, DefaultRootWindow(d), i, r, CurrentTime) == 0; break; }
    XRRFreeScreenConfigInfo(c);
  }
  XCloseDisplay(d); return ok;
}
int or_privacy(int on) { return !on; }
int or_block_input(int on) { return !on; }

/* 标注：一个按笔迹裁剪形状的置顶窗口，没画到的地方不存在，画到的地方鼠标也能穿过 */
static struct { Display *d; Window w; Pixmap pm, mk; GC g, m; } pn; static pthread_mutex_t pl = PTHREAD_MUTEX_INITIALIZER;
void or_pen(int x0, int y0, int x1, int y1, uint32_t c, int w) {
  pthread_mutex_lock(&pl);
  if (!pn.d && (pn.d = XOpenDisplay(NULL))) {
    XSetErrorHandler(xerr); Window r = DefaultRootWindow(pn.d); int s = DefaultScreen(pn.d), W = DisplayWidth(pn.d, s), H = DisplayHeight(pn.d, s); XSetWindowAttributes a; a.override_redirect = True;
    pn.w = XCreateWindow(pn.d, r, 0, 0, W, H, 0, CopyFromParent, InputOutput, CopyFromParent, CWOverrideRedirect, &a); pn.pm = XCreatePixmap(pn.d, r, W, H, DefaultDepth(pn.d, s)); pn.mk = XCreatePixmap(pn.d, r, W, H, 1);
    pn.g = XCreateGC(pn.d, pn.pm, 0, NULL); pn.m = XCreateGC(pn.d, pn.mk, 0, NULL); XSetForeground(pn.d, pn.m, 0); XFillRectangle(pn.d, pn.mk, pn.m, 0, 0, W, H); XSetForeground(pn.d, pn.m, 1);
    XShapeCombineRectangles(pn.d, pn.w, ShapeInput, 0, 0, NULL, 0, ShapeSet, Unsorted);
  }
  if (pn.d) {
    XSetForeground(pn.d, pn.g, c & 0xFFFFFF); XSetLineAttributes(pn.d, pn.g, w, LineSolid, CapRound, JoinRound); XSetLineAttributes(pn.d, pn.m, w, LineSolid, CapRound, JoinRound);
    XDrawLine(pn.d, pn.pm, pn.g, x0, y0, x1, y1); XDrawLine(pn.d, pn.mk, pn.m, x0, y0, x1, y1);
    XSetWindowBackgroundPixmap(pn.d, pn.w, pn.pm); XShapeCombineMask(pn.d, pn.w, ShapeBounding, 0, 0, pn.mk, ShapeSet); XMapRaised(pn.d, pn.w); XClearWindow(pn.d, pn.w); XFlush(pn.d);
  }
  pthread_mutex_unlock(&pl);
}
void or_pen_clear(void) { pthread_mutex_lock(&pl); if (pn.d) XCloseDisplay(pn.d); memset(&pn, 0, sizeof pn); pthread_mutex_unlock(&pl); }

/* ---- 手指触摸：用内核的 uinput 造一块虚拟触摸屏（要 root）。XTEST 没有触摸；虚拟屏幕（Xvfb、Xvnc）不读内核输入设备，造了也没用，所以要确认 X 认到了 ---- */
#define TNAME "HopHome Touch"
static int tfd = -1, ton[10], tid;
static int tseen(void) {
  static XIDeviceInfo *(*q)(Display *, int, int *); static void (*fr)(XIDeviceInfo *); static Status (*v)(Display *, int *, int *);
  if (!q) { void *h = dlopen("libXi.so.6", RTLD_NOW); if (!h) return 0; fr = dlsym(h, "XIFreeDeviceInfo"); v = dlsym(h, "XIQueryVersion"); *(void **)&q = dlsym(h, "XIQueryDevice"); if (!q || !fr || !v) { q = NULL; return 0; } }
  Display *d = XOpenDisplay(NULL); if (!d) return 0;
  XSetErrorHandler(xerr); int a = 2, b = 2, n = 0, r = 0;
  if (v(d, &a, &b) == Success) { XIDeviceInfo *i = q(d, XIAllDevices, &n); for (int k = 0; i && k < n; k++) if (i[k].enabled && !strcmp(i[k].name, TNAME)) r = 1; if (i) fr(i); }
  XCloseDisplay(d); return r;
}
static void tev(int t, int c, int v) { struct input_event e; memset(&e, 0, sizeof e); e.type = t; e.code = c; e.value = v; if (write(tfd, &e, sizeof e) < 0) return; }
int or_touch_open(void) {
  if (tfd >= 0) return 1;
  int f = open("/dev/uinput", O_WRONLY | O_NONBLOCK | O_CLOEXEC); if (f < 0) return 0;
  static const struct { int c, max, res; } A[] = {{ABS_X, 32767, 100}, {ABS_Y, 32767, 100}, {ABS_MT_SLOT, 9, 0}, {ABS_MT_TRACKING_ID, 65535, 0}, {ABS_MT_POSITION_X, 32767, 100}, {ABS_MT_POSITION_Y, 32767, 100}};
  int ok = ioctl(f, UI_SET_EVBIT, EV_KEY) >= 0 && ioctl(f, UI_SET_KEYBIT, BTN_TOUCH) >= 0 && ioctl(f, UI_SET_EVBIT, EV_ABS) >= 0 && ioctl(f, UI_SET_PROPBIT, INPUT_PROP_DIRECT) >= 0;
  for (unsigned i = 0; ok && i < sizeof A / sizeof *A; i++) { struct uinput_abs_setup s; memset(&s, 0, sizeof s); s.code = A[i].c; s.absinfo.maximum = A[i].max; s.absinfo.resolution = A[i].res; ok = ioctl(f, UI_SET_ABSBIT, A[i].c) >= 0 && ioctl(f, UI_ABS_SETUP, &s) >= 0; }
  struct uinput_setup u; memset(&u, 0, sizeof u); u.id.bustype = BUS_VIRTUAL; u.id.vendor = 0x4F52; u.id.product = 1; strcpy(u.name, TNAME);
  ok = ok && ioctl(f, UI_DEV_SETUP, &u) >= 0 && ioctl(f, UI_DEV_CREATE) >= 0;
  int seen = 0; for (int i = 0; ok && i < 20 && !(seen = tseen()); i++) usleep(100000);
  if (!seen) { close(f); return 0; }
  tfd = f; memset(ton, 0, sizeof ton); return 1;
}
int or_touch(const int *p, int n) {
  if (tfd < 0 || !in()) return 0;
  int s = DefaultScreen(id), W, H; Window r; int x, y; unsigned w, h, b, dp; if (XGetGeometry(id, RootWindow(id, s), &r, &x, &y, &w, &h, &b, &dp)) { W = (int)w; H = (int)h; } else { W = DisplayWidth(id, s); H = DisplayHeight(id, s); }
  int any = 0, was = 0; for (int i = 0; i < 10; i++) was |= ton[i];
  if (!n) return 1;
  for (int k = 0; k < n; k++, p += 4) {
    int i = p[0], f = p[1]; if (i < 0 || i > 9 || (f == 0) == !!ton[i]) continue;
    tev(EV_ABS, ABS_MT_SLOT, i);
    if (f >= 2) { tev(EV_ABS, ABS_MT_TRACKING_ID, -1); ton[i] = 0; continue; }
    int X = W > 1 ? (int)((long long)p[2] * 32767 / (W - 1)) : 0, Y = H > 1 ? (int)((long long)p[3] * 32767 / (H - 1)) : 0;
    if (!f) { tev(EV_ABS, ABS_MT_TRACKING_ID, tid = (tid + 1) & 0x7FFF); ton[i] = 1; }
    tev(EV_ABS, ABS_MT_POSITION_X, X); tev(EV_ABS, ABS_MT_POSITION_Y, Y); if (!i) { tev(EV_ABS, ABS_X, X); tev(EV_ABS, ABS_Y, Y); }
  }
  for (int i = 0; i < 10; i++) any |= ton[i];
  if (any != was) tev(EV_KEY, BTN_TOUCH, any);
  tev(EV_SYN, SYN_REPORT, 0); return 1;
}
void or_touch_close(void) { if (tfd >= 0) { close(tfd); tfd = -1; } }
int or_text_focus(void) { return -1; } /* 没有统一的办法，由操作端看光标形状 */

/* 从 PipeWire 取 Wayland 桌面的画面和光标。画面来自系统的授权窗口（见 wayland_linux.go） */
#include "wayland.h"
#include <dlfcn.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include <pipewire/pipewire.h>
#include <spa/param/video/format-utils.h>

#define FNS(X) X(pw_init) X(pw_thread_loop_new) X(pw_thread_loop_destroy) X(pw_thread_loop_get_loop) X(pw_thread_loop_start) X(pw_thread_loop_stop) X(pw_thread_loop_lock) X(pw_thread_loop_unlock) \
  X(pw_context_new) X(pw_context_destroy) X(pw_context_connect_fd) X(pw_core_disconnect) X(pw_properties_new) X(pw_stream_new) X(pw_stream_destroy) X(pw_stream_add_listener) X(pw_stream_connect) X(pw_stream_update_params) X(pw_stream_dequeue_buffer) X(pw_stream_queue_buffer)
#define DECL(f) static __typeof__(&f) p_##f;
FNS(DECL)
static int have; static pthread_once_t once = PTHREAD_ONCE_INIT;
static void load(void) {
  void *h = dlopen("libpipewire-0.3.so.0", RTLD_NOW); if (!h) return;
#define GET(f) if (!(p_##f = (__typeof__(&f))dlsym(h, #f))) return;
  FNS(GET)
  p_pw_init(NULL, NULL); have = 1;
}
int or_pw_ok(void) { pthread_once(&once, load); return have; }

struct or_pw {
  struct pw_thread_loop *loop; struct pw_context *ctx; struct pw_core *core; struct pw_stream *st; struct spa_hook hook;
  struct spa_video_info_raw f; int w, h; /* 协商到的大小，和实际取到的画面大小（可能有裁剪） */
  uint8_t *buf[2]; size_t cap[2]; int bw[2], bh[2]; int fresh, dead; /* buf[1] 正在写，buf[0] 给调用方 */
  int cx, cy, chx, chy, cw, ch, cvis; uint8_t *crgba; uint64_t cid; int cnew;
  uint64_t sent; pthread_mutex_t mu; pthread_cond_t cv; uint8_t *out;
};

static void state(void *u, enum pw_stream_state o, enum pw_stream_state s, const char *e) {
  (void)o; (void)e; or_pw *p = u;
  if (s == PW_STREAM_STATE_ERROR || s == PW_STREAM_STATE_UNCONNECTED) { pthread_mutex_lock(&p->mu); p->dead = 1; pthread_cond_broadcast(&p->cv); pthread_mutex_unlock(&p->mu); }
}
#define CURSOR_MAX 256
#define CURSOR_META(n) (int)(sizeof(struct spa_meta_cursor) + sizeof(struct spa_meta_bitmap) + (n) * (n) * 4)
static void param(void *u, uint32_t id, const struct spa_pod *q) {
  or_pw *p = u; if (!q || id != SPA_PARAM_Format) return;
  uint32_t mt, ms; if (spa_format_parse(q, &mt, &ms) < 0 || mt != SPA_MEDIA_TYPE_video || ms != SPA_MEDIA_SUBTYPE_raw || spa_format_video_raw_parse(q, &p->f) < 0) return;
  uint8_t b[1024]; struct spa_pod_builder k = SPA_POD_BUILDER_INIT(b, sizeof b); const struct spa_pod *o[4];
  o[0] = spa_pod_builder_add_object(&k, SPA_TYPE_OBJECT_ParamBuffers, SPA_PARAM_Buffers, SPA_PARAM_BUFFERS_buffers, SPA_POD_CHOICE_RANGE_Int(4, 2, 8), SPA_PARAM_BUFFERS_dataType, SPA_POD_CHOICE_FLAGS_Int((1 << SPA_DATA_MemFd) | (1 << SPA_DATA_MemPtr)));
  o[1] = spa_pod_builder_add_object(&k, SPA_TYPE_OBJECT_ParamMeta, SPA_PARAM_Meta, SPA_PARAM_META_type, SPA_POD_Id(SPA_META_Header), SPA_PARAM_META_size, SPA_POD_Int(sizeof(struct spa_meta_header)));
  o[2] = spa_pod_builder_add_object(&k, SPA_TYPE_OBJECT_ParamMeta, SPA_PARAM_Meta, SPA_PARAM_META_type, SPA_POD_Id(SPA_META_VideoCrop), SPA_PARAM_META_size, SPA_POD_Int(sizeof(struct spa_meta_region)));
  o[3] = spa_pod_builder_add_object(&k, SPA_TYPE_OBJECT_ParamMeta, SPA_PARAM_Meta, SPA_PARAM_META_type, SPA_POD_Id(SPA_META_Cursor), SPA_PARAM_META_size, SPA_POD_CHOICE_RANGE_Int(CURSOR_META(64), CURSOR_META(1), CURSOR_META(CURSOR_MAX)));
  p_pw_stream_update_params(p->st, o, 4);
}

static int swapped(uint32_t f) { return f == SPA_VIDEO_FORMAT_RGBx || f == SPA_VIDEO_FORMAT_RGBA; }
/* 光标和画面分开送来：id 为 0 是没有光标，bitmap_offset 为 0 是形状没变。每一处长度都要核对，不能越过这块内存 */
static void cursor(or_pw *p, struct spa_buffer *b) {
  struct spa_meta *mt = spa_buffer_find_meta(b, SPA_META_Cursor); if (!mt || mt->size < sizeof(struct spa_meta_cursor)) return;
  struct spa_meta_cursor *c = mt->data; if (!spa_meta_cursor_is_valid(c)) { p->cvis = 0; return; }
  p->cvis = 1; p->cx = c->position.x; p->cy = c->position.y; p->chx = c->hotspot.x; p->chy = c->hotspot.y;
  if (!c->bitmap_offset || c->bitmap_offset > mt->size || mt->size - c->bitmap_offset < sizeof(struct spa_meta_bitmap)) return;
  struct spa_meta_bitmap *m = SPA_PTROFF(c, c->bitmap_offset, struct spa_meta_bitmap); size_t left = mt->size - c->bitmap_offset;
  int w = m->size.width, h = m->size.height, st = m->stride;
  if (w <= 0 || h <= 0) { p->cvis = 0; return; } /* 应用自己把光标藏起来了 */
  if (w > CURSOR_MAX || h > CURSOR_MAX || st < w * 4 || m->offset > left || (size_t)st * (h - 1) + w * 4 > left - m->offset) return;
  uint32_t f = m->format; int rgb = f == SPA_VIDEO_FORMAT_RGBA, bgr = f == SPA_VIDEO_FORMAT_BGRA; if (!rgb && !bgr) return;
  uint8_t *o = malloc((size_t)w * h * 4), *s = SPA_PTROFF(m, m->offset, uint8_t); if (!o) return;
  uint64_t id = 1469598103934665603ull;
  for (int y = 0; y < h; y++) for (int x = 0; x < w; x++) { /* 送来的颜色已乘过透明度，还原 */
    const uint8_t *v = s + y * st + x * 4; uint8_t *q = o + (y * w + x) * 4; int a = v[3], r = v[rgb ? 0 : 2], g = v[1], bl = v[rgb ? 2 : 0];
    if (a) { r = r * 255 / a; g = g * 255 / a; bl = bl * 255 / a; }
    q[0] = r > 255 ? 255 : r; q[1] = g > 255 ? 255 : g; q[2] = bl > 255 ? 255 : bl; q[3] = a;
    for (int i = 0; i < 4; i++) id = (id ^ q[i]) * 1099511628211ull;
  }
  id = (id ^ (uint64_t)(w * 1000 + p->chx * 31 + p->chy)) * 1099511628211ull; if (!id) id = 1;
  free(p->crgba); p->crgba = o; p->cw = w; p->ch = h; p->cid = id; p->cnew = 1;
}
static void process(void *u) {
  or_pw *p = u; struct pw_buffer *n, *b = NULL;
  pthread_mutex_lock(&p->mu);
  while ((n = p_pw_stream_dequeue_buffer(p->st))) { /* 只要最新的画面；光标的变化每一份都要看 */
    cursor(p, n->buffer); struct spa_data *d = &n->buffer->datas[0]; struct spa_meta_header *hd = spa_buffer_find_meta_data(n->buffer, SPA_META_Header, sizeof *hd);
    int good = n->buffer->n_datas > 0 && d->data && d->chunk->size && !(d->chunk->flags & SPA_CHUNK_FLAG_CORRUPTED) && !(hd && hd->flags & SPA_META_HEADER_FLAG_CORRUPTED);
    if (!good) { p_pw_stream_queue_buffer(p->st, n); continue; }
    if (b) p_pw_stream_queue_buffer(p->st, b);
    b = n;
  }
  if (b) {
    struct spa_data *d = &b->buffer->datas[0]; int st = d->chunk->stride, x = 0, y = 0, w = p->f.size.width, h = p->f.size.height; size_t off = d->chunk->offset;
    if (!st) st = w * 4;
    struct spa_meta_region *r = spa_buffer_find_meta_data(b->buffer, SPA_META_VideoCrop, sizeof *r);
    if (r && spa_meta_region_is_valid(r) && r->region.position.x >= 0 && r->region.position.y >= 0 && r->region.position.x + (int64_t)r->region.size.width <= w && r->region.position.y + (int64_t)r->region.size.height <= h) { x = r->region.position.x; y = r->region.position.y; w = r->region.size.width; h = r->region.size.height; }
    w &= ~1; h &= ~1; /* 编码要双数 */
    if (w > 0 && h > 0 && st >= (x + w) * 4 && off <= d->maxsize && (size_t)st * (y + h - 1) + (x + w) * 4 <= d->maxsize - off) {
      size_t need = (size_t)w * h * 4; if (p->cap[1] < need) { free(p->buf[1]); p->buf[1] = malloc(need); p->cap[1] = p->buf[1] ? need : 0; }
      if (p->buf[1]) {
        const uint8_t *s = SPA_PTROFF(d->data, off, uint8_t); int sw = swapped(p->f.format);
        for (int i = 0; i < h; i++) {
          const uint8_t *a = s + (size_t)st * (y + i) + x * 4; uint8_t *o = p->buf[1] + (size_t)w * 4 * i;
          if (!sw) memcpy(o, a, (size_t)w * 4); else for (int j = 0; j < w; j++) { o[j*4] = a[j*4+2]; o[j*4+1] = a[j*4+1]; o[j*4+2] = a[j*4]; o[j*4+3] = 255; }
        }
        p->bw[1] = w; p->bh[1] = h; p->fresh = 1; pthread_cond_broadcast(&p->cv);
      }
    }
    p_pw_stream_queue_buffer(p->st, b);
  }
  pthread_mutex_unlock(&p->mu);
}
static const struct pw_stream_events ev = { PW_VERSION_STREAM_EVENTS, .state_changed = state, .param_changed = param, .process = process };

or_pw *or_pw_open(int fd, uint32_t node) {
  if (!or_pw_ok()) { close(fd); return NULL; }
  or_pw *p = calloc(1, sizeof *p); pthread_mutex_init(&p->mu, NULL); pthread_condattr_t a; pthread_condattr_init(&a); pthread_condattr_setclock(&a, CLOCK_MONOTONIC); pthread_cond_init(&p->cv, &a);
  p->loop = p_pw_thread_loop_new("hophome", NULL); if (p->loop) p->ctx = p_pw_context_new(p_pw_thread_loop_get_loop(p->loop), NULL, 0);
  if (!p->ctx || p_pw_thread_loop_start(p->loop) < 0) { close(fd); or_pw_close(p); return NULL; }
  p_pw_thread_loop_lock(p->loop); int ok = 0;
  if ((p->core = p_pw_context_connect_fd(p->ctx, fd, NULL, 0)) && (p->st = p_pw_stream_new(p->core, "HopHome", p_pw_properties_new(PW_KEY_MEDIA_TYPE, "Video", PW_KEY_MEDIA_CATEGORY, "Capture", PW_KEY_MEDIA_ROLE, "Screen", NULL)))) {
    p_pw_stream_add_listener(p->st, &p->hook, &ev, p); uint8_t b[1024]; struct spa_pod_builder k = SPA_POD_BUILDER_INIT(b, sizeof b); const struct spa_pod *o[1];
    /* 不提 modifier，画面就会放在普通内存里，而不是只有显卡能读的地方 */
    o[0] = spa_pod_builder_add_object(&k, SPA_TYPE_OBJECT_Format, SPA_PARAM_EnumFormat, SPA_FORMAT_mediaType, SPA_POD_Id(SPA_MEDIA_TYPE_video), SPA_FORMAT_mediaSubtype, SPA_POD_Id(SPA_MEDIA_SUBTYPE_raw),
      SPA_FORMAT_VIDEO_format, SPA_POD_CHOICE_ENUM_Id(5, SPA_VIDEO_FORMAT_BGRx, SPA_VIDEO_FORMAT_BGRx, SPA_VIDEO_FORMAT_BGRA, SPA_VIDEO_FORMAT_RGBx, SPA_VIDEO_FORMAT_RGBA),
      SPA_FORMAT_VIDEO_size, SPA_POD_CHOICE_RANGE_Rectangle(&SPA_RECTANGLE(1920, 1080), &SPA_RECTANGLE(1, 1), &SPA_RECTANGLE(16384, 16384)),
      SPA_FORMAT_VIDEO_framerate, SPA_POD_CHOICE_RANGE_Fraction(&SPA_FRACTION(60, 1), &SPA_FRACTION(0, 1), &SPA_FRACTION(240, 1)));
    ok = p_pw_stream_connect(p->st, PW_DIRECTION_INPUT, node, PW_STREAM_FLAG_AUTOCONNECT | PW_STREAM_FLAG_MAP_BUFFERS, o, 1) >= 0;
  }
  p_pw_thread_loop_unlock(p->loop); if (!ok) { or_pw_close(p); return NULL; }
  return p;
}
/* 要先锁住 mu。有新画面返回 1 */
static int await(or_pw *p, int ms) {
  struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); t.tv_sec += ms / 1000; t.tv_nsec += (long)(ms % 1000) * 1000000; if (t.tv_nsec >= 1000000000) { t.tv_sec++; t.tv_nsec -= 1000000000; }
  while (!p->fresh && !p->dead) if (pthread_cond_timedwait(&p->cv, &p->mu, &t)) break;
  return p->dead ? -1 : p->fresh;
}
int or_pw_wait(or_pw *p, int ms, int *w, int *h) { pthread_mutex_lock(&p->mu); int r = await(p, ms); if (r > 0) { *w = p->w = p->bw[1]; *h = p->h = p->bh[1]; } pthread_mutex_unlock(&p->mu); return r; }
int or_pw_next(or_pw *p, int ms, const uint8_t **o, int *st) {
  pthread_mutex_lock(&p->mu); int r = await(p, ms);
  if (r > 0 && (p->bw[1] != p->w || p->bh[1] != p->h)) r = -1; /* 分辨率变了，重开 */
  if (r > 0) { uint8_t *b = p->buf[0]; size_t c = p->cap[0]; p->buf[0] = p->buf[1]; p->cap[0] = p->cap[1]; p->buf[1] = b; p->cap[1] = c; p->fresh = 0; *o = p->buf[0]; *st = p->w * 4; }
  pthread_mutex_unlock(&p->mu); return r;
}
int or_pw_cursor(or_pw *p, or_cursor *o) {
  pthread_mutex_lock(&p->mu); int n = p->cnew; p->cnew = 0; o->x = p->cx; o->y = p->cy; o->visible = p->cvis; o->hx = p->chx; o->hy = p->chy; o->w = p->cw; o->h = p->ch; o->id = p->cid; o->rgba = NULL;
  if (n) { free(p->out); if ((p->out = malloc((size_t)p->cw * p->ch * 4))) memcpy(p->out, p->crgba, (size_t)p->cw * p->ch * 4); o->rgba = p->out; }
  pthread_mutex_unlock(&p->mu); return n;
}
void or_pw_close(or_pw *p) {
  if (!p) return;
  if (p->loop) p_pw_thread_loop_stop(p->loop);
  if (p->st) p_pw_stream_destroy(p->st);
  if (p->core) p_pw_core_disconnect(p->core);
  if (p->ctx) p_pw_context_destroy(p->ctx);
  if (p->loop) p_pw_thread_loop_destroy(p->loop);
  for (int i = 0; i < 2; i++) free(p->buf[i]);
  free(p->crgba); free(p->out); pthread_mutex_destroy(&p->mu); pthread_cond_destroy(&p->cv); free(p);
}

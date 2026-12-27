#ifndef OR_WAYLAND_H
#define OR_WAYLAND_H
#include "plat.h"
typedef struct or_pw or_pw;
int or_pw_ok(void);                       /* 系统里有没有 PipeWire，第一次用时才加载，没有也不影响 X11 */
or_pw *or_pw_open(int fd, uint32_t node); /* fd 交给它，由它关 */
int or_pw_wait(or_pw *p, int ms, int *w, int *h); /* 等到第一帧，得到大小；0=超时 -1=断了 */
int or_pw_next(or_pw *p, int ms, const uint8_t **bgra, int *stride); /* 和 or_cap_next 一样 */
int or_pw_cursor(or_pw *p, or_cursor *o);
void or_pw_close(or_pw *p);
#endif

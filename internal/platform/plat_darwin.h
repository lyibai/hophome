#ifndef OR_PLAT_DARWIN_H
#define OR_PLAT_DARWIN_H
#include <stdint.h>
int or_mac_access(int ask); /* 1=能录屏 2=能注入键鼠；ask 时弹出系统的授权提示 */
int or_mac_locked(void);
void or_loop(void); /* 主线程的事件循环：画标注的窗口、前台程序的变化都靠它 */
void or_loop_stop(void);
long or_pb_count(void);
char *or_pb_text(void);
void or_pb_set_text(const char *);
char *or_pb_files(void);
void or_pb_set_files(const char *);
void *or_pb_image(int *n);
void or_pb_set_image(const void *, int n);
typedef struct or_snd or_snd;
or_snd *or_snd_open(void);
int or_snd_read(or_snd *, int16_t *pcm, int n);
void or_snd_close(or_snd *);
#endif

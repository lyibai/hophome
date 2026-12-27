#include <stdint.h>
typedef struct or_aud or_aud;
or_aud *or_aud_open(int loopback);
int or_aud_read(or_aud *a, int16_t *out, int frames);
int or_aud_write(or_aud *a, const int16_t *in, int frames);
void or_aud_close(or_aud *a);
int or_aud_note(or_aud *a); /* 采集中发现的问题，读后清零：1 我们静音后这块声卡采不到声音，2 电脑原本就静音且采不到 */
void or_aud_nomute(void); /* 解除我们的静音，这块声卡以后不再静音 */
int or_aud_mute(int on); /* 本机扬声器静音 / 恢复原状；默认设备换了会跟着换 */

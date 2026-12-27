#define WIN32_LEAN_AND_MEAN
#define COBJMACROS
#define INITGUID
#include "wasapi_windows.h"
#include <windows.h>
#include <initguid.h>
#include <mmdeviceapi.h>
#include <audioclient.h>
#include <endpointvolume.h>
#include <audiopolicy.h>
#include <mmreg.h>
#include <stdlib.h>
#include <string.h>

DEFINE_GUID(OR_CLSID_Enum, 0xBCDE0395, 0xE52F, 0x467C, 0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E);
DEFINE_GUID(OR_IID_Enum, 0xA95664D2, 0x9614, 0x4F35, 0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6);
DEFINE_GUID(OR_IID_Client, 0x1CB9AD4C, 0xDBFA, 0x4C32, 0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2);
DEFINE_GUID(OR_IID_Cap, 0xC8ADBD64, 0xE71E, 0x48A0, 0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17);
DEFINE_GUID(OR_IID_Ren, 0xF294ACFC, 0x3146, 0x4483, 0xA7, 0xBF, 0xAD, 0xDC, 0xA7, 0xC2, 0x60, 0xE2);
DEFINE_GUID(OR_FLOAT, 0x00000003, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71);

DEFINE_GUID(OR_IID_Vol, 0x5CDF2C82, 0x841E, 0x4546, 0x97, 0x22, 0x0C, 0xF7, 0x40, 0x78, 0x22, 0x9A);

DEFINE_GUID(OR_IID_Mgr, 0x77AA99A0, 0x1BD6, 0x484F, 0x8B, 0xC7, 0x2C, 0x65, 0x4C, 0x9A, 0x9B, 0x6F);
DEFINE_GUID(OR_IID_Meter, 0xC02216F6, 0x8C67, 0x4B5B, 0x9D, 0x00, 0xD0, 0x08, 0xE7, 0x3E, 0x00, 0x64);

/* mingw 的头文件没有声明这个接口 */
typedef struct or_meter { struct { HRESULT(STDMETHODCALLTYPE *q)(struct or_meter *, REFIID, void **); ULONG(STDMETHODCALLTYPE *a)(struct or_meter *); ULONG(STDMETHODCALLTYPE *release)(struct or_meter *); HRESULT(STDMETHODCALLTYPE *peak)(struct or_meter *, float *); } *v; } or_meter;

#define CAPN 48000
struct or_aud {
  IMMDeviceEnumerator *en; IMMDevice *dev; IAudioClient *cl; IAudioCaptureClient *cap; IAudioRenderClient *ren;
  int rate, ch, bits, flt; UINT32 size; double pos; float pl, pr;
  int16_t q[CAPN * 2]; int n; ULONGLONG t0; ULONGLONG made; int loop; ULONGLONG chk, loud; LPWSTR id; int note, told;
};
static LPWSTR mdev, ndev; static BOOL mwas; /* 被我们静音的设备、静音后采不到声音的设备、原来是否静音 */

/* 这个设备上正在播放的程序有多响（程序自己的音量，不受设备音量和静音影响）；查不了返回 -1 */
static float playing(IMMDevice *d) {
  IAudioSessionManager2 *m = NULL; IAudioSessionEnumerator *e = NULL; float top = 0; int n = 0;
  if (FAILED(IMMDevice_Activate(d, &OR_IID_Mgr, CLSCTX_ALL, NULL, (void **)&m))) return -1;
  if (SUCCEEDED(IAudioSessionManager2_GetSessionEnumerator(m, &e))) {
    IAudioSessionEnumerator_GetCount(e, &n);
    for (int i = 0; i < n; i++) {
      IAudioSessionControl *c = NULL; or_meter *t = NULL; AudioSessionState st; float v = 0;
      if (FAILED(IAudioSessionEnumerator_GetSession(e, i, &c))) continue;
      if (SUCCEEDED(IAudioSessionControl_GetState(c, &st)) && st == AudioSessionStateActive && SUCCEEDED(IAudioSessionControl_QueryInterface(c, &OR_IID_Meter, (void **)&t))) {
        if (SUCCEEDED(t->v->peak(t, &v)) && v > top) top = v;
        t->v->release(t);
      }
      IAudioSessionControl_Release(c);
    }
    IAudioSessionEnumerator_Release(e);
  } else top = -1;
  IAudioSessionManager2_Release(m); return top;
}
/* 该采哪个设备：默认设备在响就用它；它没响而别的设备（显示器、耳机、单独给某个程序指定的）在响，就用那个 */
static IMMDevice *best(IMMDeviceEnumerator *en, LPCWSTR cur) {
  IMMDevice *d = NULL; IMMDeviceCollection *l = NULL; UINT n = 0;
  if (FAILED(IMMDeviceEnumerator_GetDefaultAudioEndpoint(en, eRender, eConsole, &d))) d = NULL;
  float p = d ? playing(d) : 0; if (p > .0005f || p < 0) return d;
  if (SUCCEEDED(IMMDeviceEnumerator_EnumAudioEndpoints(en, eRender, DEVICE_STATE_ACTIVE, &l))) {
    IMMDeviceCollection_GetCount(l, &n); IMMDevice *keep = NULL;
    for (UINT i = 0; i < n; i++) {
      IMMDevice *x = NULL; if (FAILED(IMMDeviceCollection_Item(l, i, &x))) continue;
      LPWSTR s = NULL; IMMDevice_GetId(x, &s); int same = cur && s && !wcscmp(s, cur); if (s) CoTaskMemFree(s);
      if (playing(x) > .0005f) { if (d) IMMDevice_Release(d); if (keep) IMMDevice_Release(keep); IMMDeviceCollection_Release(l); return x; }
      if (same && !keep) keep = x; else IMMDevice_Release(x);
    }
    IMMDeviceCollection_Release(l);
    if (keep) { if (d) IMMDevice_Release(d); return keep; } /* 都没声音：不换，免得歌曲间隙来回切 */
  }
  return d;
}

or_aud *or_aud_open(int loopback) {
  CoInitializeEx(NULL, COINIT_MULTITHREADED);
  or_aud *a = calloc(1, sizeof *a); WAVEFORMATEX *f = NULL; a->loop = loopback;
  if (FAILED(CoCreateInstance(&OR_CLSID_Enum, NULL, CLSCTX_ALL, &OR_IID_Enum, (void **)&a->en)) ||
      (loopback ? !(a->dev = best(a->en, NULL)) : FAILED(IMMDeviceEnumerator_GetDefaultAudioEndpoint(a->en, eRender, eConsole, &a->dev))) ||
      FAILED(IMMDevice_Activate(a->dev, &OR_IID_Client, CLSCTX_ALL, NULL, (void **)&a->cl)) || FAILED(IAudioClient_GetMixFormat(a->cl, &f))) goto bad;
  IMMDevice_GetId(a->dev, &a->id);
  a->rate = f->nSamplesPerSec; a->ch = f->nChannels; a->bits = f->wBitsPerSample;
  a->flt = f->wFormatTag == WAVE_FORMAT_IEEE_FLOAT || (f->wFormatTag == WAVE_FORMAT_EXTENSIBLE && IsEqualGUID(&((WAVEFORMATEXTENSIBLE *)f)->SubFormat, &OR_FLOAT));
  if ((a->flt && a->bits != 32) || (!a->flt && a->bits != 16 && a->bits != 32)) goto bad;
  if (FAILED(IAudioClient_Initialize(a->cl, AUDCLNT_SHAREMODE_SHARED, loopback ? AUDCLNT_STREAMFLAGS_LOOPBACK : 0, loopback ? 2000000 : 1000000, 0, f, NULL))) goto bad;
  IAudioClient_GetBufferSize(a->cl, &a->size);
  if (FAILED(loopback ? IAudioClient_GetService(a->cl, &OR_IID_Cap, (void **)&a->cap) : IAudioClient_GetService(a->cl, &OR_IID_Ren, (void **)&a->ren))) goto bad;
  if (FAILED(IAudioClient_Start(a->cl))) goto bad;
  CoTaskMemFree(f); a->t0 = a->chk = a->loud = GetTickCount64(); return a;
bad:
  if (f) CoTaskMemFree(f);
  or_aud_close(a); return NULL;
}

static float smp(or_aud *a, const BYTE *p, int i, int c) {
  if (c >= a->ch) c = 0;
  int k = i * a->ch + c;
  return a->flt ? ((const float *)p)[k] : a->bits == 16 ? ((const int16_t *)p)[k] / 32768.f : ((const int32_t *)p)[k] / 2147483648.f;
}
static int16_t s16(float v) { v *= 32767.f; return v > 32767 ? 32767 : v < -32768 ? -32768 : (int16_t)v; }

/* 读满 frames 帧（48 kHz 双声道）。没有程序在播放时环回不出数据，按时钟补静音，调用方据此停发 */
int or_aud_read(or_aud *a, int16_t *out, int frames) {
  for (;;) {
    UINT32 pk = 0; if (FAILED(IAudioCaptureClient_GetNextPacketSize(a->cap, &pk))) return -1;
    while (pk) {
      BYTE *p; UINT32 n; DWORD fl; if (FAILED(IAudioCaptureClient_GetBuffer(a->cap, &p, &n, &fl, NULL, NULL))) return -1;
      double step = a->rate / 48000.0;
      for (UINT32 i = 0; i < n; i++) { /* 线性插值重采样到 48 kHz；多数设备本来就是 48 kHz，相当于直通 */
        float l = 0, r = 0; if (!(fl & AUDCLNT_BUFFERFLAGS_SILENT)) { l = smp(a, p, i, 0); r = smp(a, p, i, 1); }
        while (a->pos < 1.0) { if (a->n < CAPN) { float k = (float)a->pos; a->q[a->n * 2] = s16(a->pl + (l - a->pl) * k); a->q[a->n * 2 + 1] = s16(a->pr + (r - a->pr) * k); a->n++; a->made++; } a->pos += step; }
        a->pos -= 1.0; a->pl = l; a->pr = r; if (l > 1e-4f || l < -1e-4f || r > 1e-4f || r < -1e-4f) a->loud = GetTickCount64();
      }
      IAudioCaptureClient_ReleaseBuffer(a->cap, n);
      if (FAILED(IAudioCaptureClient_GetNextPacketSize(a->cap, &pk))) return -1;
    }
    ULONGLONG now = GetTickCount64(), want = (now - a->t0) * 48;
    if (now - a->chk > 1000 && now - a->loud > 1000) { /* 采不到声音：换了播放设备，还是静音后采不到 */
      a->chk = now;
      if (playing(a->dev) > .001f) {
        IAudioEndpointVolume *v = NULL; BOOL m = FALSE; if (SUCCEEDED(IMMDevice_Activate(a->dev, &OR_IID_Vol, CLSCTX_ALL, NULL, (void **)&v))) { IAudioEndpointVolume_GetMute(v, &m); IAudioEndpointVolume_Release(v); }
        if (m && now - a->loud > 2000 && !a->told) { a->told = 1; a->note = mdev && a->id && !wcscmp(mdev, a->id) && !mwas ? 1 : 2; }
      } else {
        LPWSTR s = NULL; IMMDevice *d = best(a->en, a->id); if (d) { IMMDevice_GetId(d, &s); IMMDevice_Release(d); }
        int ch = s && a->id && wcscmp(s, a->id); if (s) CoTaskMemFree(s); if (ch || !d) return 1;
      }
    }
    if (want > a->made + 48 * 200) { while (a->made + 48 * 60 < want) { if (a->n < CAPN) { a->q[a->n * 2] = a->q[a->n * 2 + 1] = 0; a->n++; } a->made++; } }
    if (a->n >= frames) { memcpy(out, a->q, (size_t)frames * 4); a->n -= frames; memmove(a->q, a->q + frames * 2, (size_t)a->n * 4); return 0; }
    Sleep(5);
  }
}

int or_aud_write(or_aud *a, const int16_t *in, int frames) {
  int o = (int)((long long)frames * a->rate / 48000), done = 0;
  for (int t = 0; done < o && t < 100; t++) {
    UINT32 pad; if (FAILED(IAudioClient_GetCurrentPadding(a->cl, &pad))) return -1;
    int n = (int)(a->size - pad); if (n > o - done) n = o - done; if (n <= 0) { Sleep(5); continue; }
    BYTE *p; if (FAILED(IAudioRenderClient_GetBuffer(a->ren, n, &p))) return -1;
    for (int i = 0; i < n; i++) {
      int s = (int)((long long)(done + i) * 48000 / a->rate); if (s >= frames) s = frames - 1;
      for (int c = 0; c < a->ch; c++) { int v = c < 2 ? in[s * 2 + c] : 0, k = i * a->ch + c; if (a->flt) ((float *)p)[k] = v / 32768.f; else if (a->bits == 16) ((int16_t *)p)[k] = (int16_t)v; else ((int32_t *)p)[k] = v << 16; }
    }
    if (FAILED(IAudioRenderClient_ReleaseBuffer(a->ren, n, 0))) return -1;
    done += n;
  }
  return 0;
}

void or_aud_close(or_aud *a) {
  if (!a) return;
  if (a->cl) IAudioClient_Stop(a->cl);
  if (a->cap) IAudioCaptureClient_Release(a->cap);
  if (a->ren) IAudioRenderClient_Release(a->ren);
  if (a->cl) IAudioClient_Release(a->cl);
  if (a->dev) IMMDevice_Release(a->dev);
  if (a->en) IMMDeviceEnumerator_Release(a->en);
  if (a->id) CoTaskMemFree(a->id);
  free(a);
}

/* 环回采集一般取端点音量之前的声音，端点静音后操作者照样听得到；少数声卡不是，由 or_aud_note 发现后放弃静音。调用方保证不并发 */
static int setmute(IMMDevice *d, BOOL on, BOOL *was) {
  IAudioEndpointVolume *v = NULL; if (FAILED(IMMDevice_Activate(d, &OR_IID_Vol, CLSCTX_ALL, NULL, (void **)&v))) return -1;
  if (was) IAudioEndpointVolume_GetMute(v, was);
  HRESULT r = IAudioEndpointVolume_SetMute(v, on, NULL); IAudioEndpointVolume_Release(v); return FAILED(r) ? -1 : 0;
}
int or_aud_note(or_aud *a) { int n = a->note; a->note = 0; return n; }
void or_aud_nomute(void) { if (!mdev) return; if (ndev) CoTaskMemFree(ndev); size_t n = (wcslen(mdev) + 1) * sizeof(WCHAR); if ((ndev = CoTaskMemAlloc(n))) memcpy(ndev, mdev, n); or_aud_mute(0); }
int or_aud_mute(int on) {
  CoInitializeEx(NULL, COINIT_MULTITHREADED);
  IMMDeviceEnumerator *en = NULL; IMMDevice *d = NULL; LPWSTR id = NULL; int r = -1;
  if (FAILED(CoCreateInstance(&OR_CLSID_Enum, NULL, CLSCTX_ALL, &OR_IID_Enum, (void **)&en))) return -1;
  if (on && SUCCEEDED(IMMDeviceEnumerator_GetDefaultAudioEndpoint(en, eRender, eConsole, &d))) IMMDevice_GetId(d, &id);
  if (mdev && !(id && !wcscmp(id, mdev))) { /* 恢复，或默认设备已经换了 */
    IMMDevice *o = NULL; r = 0;
    if (!mwas && SUCCEEDED(IMMDeviceEnumerator_GetDevice(en, mdev, &o))) { r = setmute(o, FALSE, NULL); IMMDevice_Release(o); }
    CoTaskMemFree(mdev); mdev = NULL;
  } else if (!on) r = 0;
  if (id && ndev && !wcscmp(id, ndev)) { CoTaskMemFree(id); id = NULL; r = -1; }
  if (id && !mdev) { r = setmute(d, TRUE, &mwas); if (!r) { mdev = id; id = NULL; } } else if (id) r = 0;
  if (id) CoTaskMemFree(id);
  if (d) IMMDevice_Release(d);
  IMMDeviceEnumerator_Release(en); return r;
}

// 播放远程电脑的声音（Opus）
export const load = src => load[src] ??= new Promise((ok, no) => { const s = document.createElement('script'); s.src = src; s.onload = ok; s.onerror = () => { delete load[src]; no(new Error('加载失败')); }; document.head.append(s); });
export class Sound {
  constructor() { this.vol = 1; this.next = 0; this.got = this.bad = 0; this.lag = .06; }
  // iOS 26 以前没有 AudioDecoder：用软件解 Opus，流量只有未压缩声音的几分之一
  static soft() { return Sound.od ??= (async () => { try { await load('vendor/opusdec.js'); const w = await OpusDec({ locateFile: f => 'vendor/' + f }); return w._od_open() ? null : w; } catch { return null; } })().then(w => Sound.w = w); }
  start() {
    if (this.cx) return; const C = window.AudioContext || window.webkitAudioContext; if (!C) return;
    try { navigator.audioSession && (navigator.audioSession.type = 'playback'); } catch { } // iOS：静音开关打开时也出声
    try { this.cx = new C({ sampleRate: 48000, latencyHint: 'interactive' }); } catch { this.cx = new C(); } this.g = this.cx.createGain(); this.g.gain.value = this.vol; this.g.connect(this.cx.destination);
    // 浏览器要求先有一次点击或按键才放声音。触屏上按下（pointerdown）不算，手指抬起才算；切到后台再回来、来过电话也会停（interrupted）
    this.wake = () => { const c = this.cx; if (!c || c.state === 'running' || document.hidden) return; try { const s = c.createBufferSource(); s.buffer = c.createBuffer(1, 1, 48000); s.connect(c.destination); s.start(); } catch { } c.resume().catch(() => { }); };
    this.cx.onstatechange = () => this.onstate && this.onstate(); for (const e of Sound.EV) addEventListener(e, this.wake, true); document.addEventListener('visibilitychange', this.wake); this.wake();
  }
  static EV = ['pointerdown', 'pointerup', 'touchend', 'click', 'keydown'];
  get blocked() { return !!this.cx && this.cx.state !== 'running'; }
  volume(v) { this.vol = v; if (this.g) this.g.gain.value = v; }
  stop() { if (!this.cx) return; for (const e of Sound.EV) removeEventListener(e, this.wake, true); document.removeEventListener('visibilitychange', this.wake); this.cx.onstatechange = null; try { this.d && this.d.state !== 'closed' && this.d.close(); } catch { } this.d = null; this.cx.close().catch(() => { }); this.cx = null; this.next = 0; }
  feed(b) {
    if (!this.cx || b.length < 3) return; if (this.cx.state !== 'running') { this.onblocked && this.onblocked(); return; } this.got++;
    if (b[1] !== 1) return;
    if (Sound.w) { const w = Sound.w; w.HEAPU8.set(b.subarray(2, 4002), w._od_in()); const n = w._od_decode(Math.min(4000, b.length - 2)); if (n > 0) { const o = w._od_out() >> 2, a = this.cx.createBuffer(2, n, 48000), l = a.getChannelData(0), r = a.getChannelData(1), H = w.HEAPF32; for (let i = 0; i < n; i++) { l[i] = H[o + i * 2]; r[i] = H[o + i * 2 + 1]; } this.play(a); } return; }
    if (!this.d) { this.ts = 0; this.d = new AudioDecoder({ output: f => { if (this.cx) { const a = this.cx.createBuffer(f.numberOfChannels, f.numberOfFrames, f.sampleRate); for (let c = 0; c < f.numberOfChannels; c++) f.copyTo(a.getChannelData(c), { planeIndex: c, format: 'f32-planar' }); this.play(a); } f.close(); }, error: () => { this.d = null; if (++this.bad > 2) Sound.soft(); } }); this.d.configure({ codec: 'opus', sampleRate: 48000, numberOfChannels: 2 }); } // 浏览器自带的解不了就换软件解
    try { this.d.decode(new EncodedAudioChunk({ type: 'key', timestamp: this.ts, data: b.subarray(2) })); this.ts += 20000; } catch { this.d = null; }
  }
  play(a) { // 抖动缓冲：断过就多垫一点，积压太多就追上来，延迟不会越听越大
    const now = this.cx.currentTime; if (this.next < now + .005) { if (this.next && now - this.next < .5) this.lag = Math.min(.25, this.lag + .02); this.next = now + this.lag; } else if (this.next > now + this.lag + .3) return; else this.lag = Math.max(.05, this.lag - .00005);
    const s = this.cx.createBufferSource(); s.buffer = a; s.connect(this.g); s.start(this.next); this.next += a.duration; this.peak = Math.max((this.peak || 0) * .9, Math.abs(a.getChannelData(0)[a.length >> 1]));
  }
}

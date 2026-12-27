// 远程终端，用 xterm.js 显示
import { load } from './sound.js';
import { tr } from './say.js';
const enc = new TextEncoder(), dec = new TextDecoder();
export async function term(root, s, touch) {
  if (!document.querySelector('link[href="vendor/xterm.css"]')) document.head.append(Object.assign(document.createElement('link'), { rel: 'stylesheet', href: 'vendor/xterm.css' }));
  const early = []; s.onmessage = b => early.push(b); await load('vendor/xterm.js'); await load('vendor/xterm-addon-fit.js');
  const box = document.createElement('div'), t = new Terminal({ fontSize: 14, fontFamily: 'ui-monospace, Menlo, Consolas, monospace', scrollback: 5000, cursorBlink: true, theme: { background: '#0b0f17' } }), fit = new FitAddon.FitAddon(), json = m => s.send(new Uint8Array([2, ...enc.encode(JSON.stringify(m))])); let ctrl = null;
  box.className = 'xt'; root.replaceChildren(box); t.loadAddon(fit); t.open(box); fit.fit();
  const say = d => { if (ctrl?.on && d.length === 1) { d = String.fromCharCode(d.toUpperCase().charCodeAt(0) & 31); ctrl.set(false); } if (d) s.send(new Uint8Array([4, ...enc.encode(d)])); };
  s.onmessage = b => { if (b[0] === 4) t.write(b.subarray(1)); else if (b[0] === 2 && JSON.parse(dec.decode(b.subarray(1))).t === 'exit') { t.write('\r\n\x1b[90m' + tr('终端已经结束') + '\x1b[0m'); t.options.disableStdin = true; } }; 
  json({ t: 'resize', cols: t.cols, rows: t.rows }); early.forEach(s.onmessage); t.onData(say); t.onResize(({ cols, rows }) => json({ t: 'resize', cols, rows })); new ResizeObserver(() => { if (box.isConnected && box.clientHeight) fit.fit(); }).observe(box);
  if (touch) { /* 手机键盘上没有的键 */
    const row = document.createElement('div'); row.className = 'keys'; for (const [n, k] of [['Esc', '\x1b'], ['Tab', '\t'], ['Ctrl', ''], ['↑', '\x1b[A'], ['↓', '\x1b[B'], ['←', '\x1b[D'], ['→', '\x1b[C']]) { const b = Object.assign(document.createElement('button'), { textContent: n }); b.onpointerdown = e => e.preventDefault(); b.onclick = () => { if (k) say(k); else ctrl.set(!ctrl.on); t.focus(); }; if (!k) ctrl = { on: false, set(v) { this.on = v; b.setAttribute('aria-pressed', v); } }; row.append(b); } root.append(row);
  }
  t.focus(); return t;
}

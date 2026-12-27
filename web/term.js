// 远程终端，用 xterm.js 显示
import { load } from './sound.js';
import { tr } from './say.js';
const enc = new TextEncoder(), dec = new TextDecoder();
export async function term(root, s, touch, toast) {
  if (!document.querySelector('link[href="vendor/xterm.css"]')) document.head.append(Object.assign(document.createElement('link'), { rel: 'stylesheet', href: 'vendor/xterm.css' }));
  const early = [], key = [...crypto.getRandomValues(new Uint8Array(16))].map(x => x.toString(16).padStart(2, '0')).join(''); let got = 0, off = false; s.onmessage = b => early.push(b); await load('vendor/xterm.js'); await load('vendor/xterm-addon-fit.js');
  const box = document.createElement('div'), t = new Terminal({ fontSize: 14, fontFamily: 'ui-monospace, Menlo, Consolas, monospace', scrollback: 5000, cursorBlink: true, theme: { background: '#0b0f17' } }), fit = new FitAddon.FitAddon(), json = m => s.send(new Uint8Array([2, ...enc.encode(JSON.stringify(m))])); let ctrl = null;
  box.className = 'xt'; root.replaceChildren(box); t.loadAddon(fit); t.open(box); fit.fit();
  const say = d => { if (ctrl?.on && d.length === 1) { d = String.fromCharCode(d.toUpperCase().charCodeAt(0) & 31); ctrl.set(false); } if (d && !off) s.send(new Uint8Array([4, ...enc.encode(d)])); };
  const note = x => t.write('\r\n\x1b[90m' + x + '\x1b[0m\r\n'), ui = {
    over: false, term: t, dispose() { t.dispose(); }, bye() { if (!off) json({ t: 'bye' }); },
    /* 断线的提示不能写进终端里：Windows 的命令行按行号改写屏幕，多出来的行会让后面的内容错位 */
    lost() { off = true; root.classList.add('off'); }, resume(n) { off = false; root.classList.remove('off'); hook(n); }, give() { }
  };
  const hook = n => { s = n; s.onmessage = take; json({ t: 'resize', cols: t.cols, rows: t.rows, key, at: got }); };
  const take = b => { if (b[0] === 4) { got += b.length - 1; return t.write(b.subarray(1)); } if (b[0] !== 2) return; const m = JSON.parse(dec.decode(b.subarray(1))).t; if (m === 'exit') { ui.over = true; note(tr('终端已经结束')); t.options.disableStdin = true; } else if (m === 'new' && got) { got = 0; t.reset(); toast(tr('原来的终端已经不在了，这是新开的')); } else if (m === 'back') toast(tr('终端已接回')); };
  hook(s); early.forEach(take); t.onData(say); t.onResize(({ cols, rows }) => off || json({ t: 'resize', cols, rows })); new ResizeObserver(() => { if (box.isConnected && box.clientHeight) fit.fit(); }).observe(box);
  if (touch) { /* 手机键盘上没有的键 */
    const row = document.createElement('div'); row.className = 'keys'; for (const [n, k] of [['Esc', '\x1b'], ['Tab', '\t'], ['Ctrl', ''], ['↑', '\x1b[A'], ['↓', '\x1b[B'], ['←', '\x1b[D'], ['→', '\x1b[C']]) { const b = Object.assign(document.createElement('button'), { textContent: n }); b.onpointerdown = e => e.preventDefault(); b.onclick = () => { if (k) say(k); else ctrl.set(!ctrl.on); t.focus(); }; if (!k) ctrl = { on: false, set(v) { this.on = v; b.setAttribute('aria-pressed', v); } }; row.append(b); } root.append(row);
  }
  t.focus(); return ui;
}

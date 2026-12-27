// 手机键盘上没有的键。Ctrl、Alt 这些先点一下，再按别的键或点画面，就是组合键
import { tr } from './say.js';
const PUNCT = { '-': 'Minus', '=': 'Equal', '[': 'BracketLeft', ']': 'BracketRight', ';': 'Semicolon', "'": 'Quote', '`': 'Backquote', '\\': 'Backslash', ',': 'Comma', '.': 'Period', '/': 'Slash', ' ': 'Space', '\n': 'Enter' };
export const codeOf = c => /^[a-z]$/i.test(c) ? 'Key' + c.toUpperCase() : /^\d$/.test(c) ? 'Digit' + c : PUNCT[c];
export class Keys {
  /* key(code, down) 发一个键；paste() 粘贴这台设备复制的内容 */
  constructor(root, key, paste) { this.root = root; this.key = key; this.paste = paste; this.on = new Set(); }
  build(os) {
    const apple = os === 'darwin', cmd = apple ? 'MetaLeft' : 'ControlLeft', b = (t, f, label) => { const n = Object.assign(document.createElement('button'), { textContent: t, onclick: f }); if (label) n.setAttribute('aria-label', label); n.onpointerdown = e => e.preventDefault(); /* 不让键盘收起来 */ return n; };
    const mod = (t, c) => { const n = b(t, () => { if (this.on.delete(c)) { if (c === 'MetaLeft') this.tap(c); } /* 点两下 Win 就是单按它 */ else this.on.add(c); this.show(); }); n.dataset.mod = c; n.setAttribute('aria-pressed', false); return n; }, k = (t, c, label) => b(t, () => this.tap(c), label), sc = (t, c) => b(t, () => { this.on.clear(); this.on.add(cmd); this.tap(c); });
    this.on.clear(); this.root.replaceChildren(b(tr('粘贴'), () => { this.on.clear(); this.show(); this.paste(); }), sc(tr('复制'), 'KeyC'), sc(tr('撤销'), 'KeyZ'), k('Esc', 'Escape'), k('Tab', 'Tab'), mod('Ctrl', 'ControlLeft'), mod(apple ? '⌥' : 'Alt', 'AltLeft'), mod('Shift', 'ShiftLeft'), mod(apple ? '⌘' : 'Win', 'MetaLeft'),
      k('←', 'ArrowLeft', tr('左')), k('↑', 'ArrowUp', tr('上')), k('↓', 'ArrowDown', tr('下')), k('→', 'ArrowRight', tr('右')), k('Del', 'Delete'), k('Home', 'Home'), k('End', 'End'), k('PgUp', 'PageUp'), k('PgDn', 'PageDown'), ...Array.from({ length: 12 }, (_, i) => k('F' + (i + 1), 'F' + (i + 1))));
  }
  show() { for (const n of this.root.querySelectorAll('[data-mod]')) n.setAttribute('aria-pressed', this.on.has(n.dataset.mod)); }
  /* 按着点中的组合键做 f，做完松开 */
  with(f) { const m = [...this.on]; m.forEach(c => this.key(c, true)); f(); m.reverse().forEach(c => this.key(c, false)); this.on.clear(); this.show(); }
  tap(c) { this.with(() => { this.key(c, true); this.key(c, false); }); }
  /* 打出来的字：有组合键时按键发，处理了就返回 true */
  type(s) { const c = this.on.size && [...s].length === 1 && codeOf(s); if (!c) return false; this.tap(c); return true; }
}

// 界面语言：代码里写中文，浏览器语言不是中文时查 en.js 换成英文
import { en } from './en.js';
let l = ''; try { l = localStorage.getItem('hop_lang') || ''; } catch { }
export const zh = (l || navigator.language || 'zh').toLowerCase().startsWith('zh');
export const setLang = v => { localStorage.setItem('hop_lang', v); location.reload(); };
export const tr = (s, ...a) => (zh ? s : en[s] ?? s).replace(/\{(\d)\}/g, (_, i) => a[i]);
/* 电脑发来的提示：「前半句：后半句」逐段换 */
export const line = s => String(s).split('：').map(x => tr(x)).join(zh ? '：' : ': ');
export function page() {
  if (zh) return; document.documentElement.lang = 'en'; document.title = tr(document.title);
  const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); for (let n; n = w.nextNode();) { const s = n.data.trim(); if (s && en[s]) n.data = n.data.replace(s, en[s]); }
  for (const n of document.querySelectorAll('[aria-label],[placeholder]')) for (const k of ['aria-label', 'placeholder']) { const v = n.getAttribute(k); if (v && en[v]) n.setAttribute(k, en[v]); }
}

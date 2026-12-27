// 签名的中继名单，和 internal/roster 对应。只有存下的中继都找不到电脑时才用到
import { cat, unb64 } from './e2e.js';
const enc = new TextEncoder(), dec = new TextDecoder(), std = s => unb64(s.replace(/=+$/, ''));
export async function open(key, text) {
  const f = JSON.parse(text), list = std(f.list), k = await crypto.subtle.importKey('raw', std(key), { name: 'Ed25519' }, false, ['verify']);
  if (!await crypto.subtle.verify({ name: 'Ed25519' }, k, std(f.sig), cat(enc.encode('hophome-list-v1|'), list))) throw new Error('名单的签名不对');
  const l = JSON.parse(dec.decode(list)); if (Date.parse(l.until) < Date.now()) throw new Error('名单已经过期'); return l;
}
/* 和电脑用同一规则算出去哪几台碰头 */
export async function byRule(box, es, n) {
  const s = (await Promise.all(es.map(async e => [[...new Uint8Array(await crypto.subtle.digest('SHA-256', enc.encode(box + '|' + e.url)))].map(x => x.toString(16).padStart(2, '0')).join(''), e]))).sort((a, b) => a[0] < b[0] ? -1 : 1), own = new Set(), r = [];
  for (const [, e] of s) if (r.length < n && !own.has(e.owner)) { own.add(e.owner); r.push(e); } return r;
}
export async function find(lists, box, n = 4) {
  const es = [];
  for (const s of lists || []) {
    const got = (await Promise.all(s.urls.map(async u => { try { const r = await fetch(u, { cache: 'no-cache', credentials: 'omit', signal: AbortSignal.timeout(8000) }); return await open(s.key, await r.text()); } catch (e) { console.warn(u, e.message); } }))).filter(Boolean).sort((a, b) => Date.parse(b.at) - Date.parse(a.at))[0];
    for (const e of got?.relays || []) if (!es.some(x => x.url === e.url)) es.push(e);
  }
  return (await byRule(box, es, n)).map(e => e.url);
}

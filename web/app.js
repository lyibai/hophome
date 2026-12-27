import { newKey, b64, unb64 } from './e2e.js';
import { dial, direct, more, hop, own, signalOf, CONNECT, PAIR } from './session.js';
import { find, near } from './roster.js';
import { tr, line, page, zh, setLang } from './say.js';
import { Sound } from './sound.js';
import { Files, dropped } from './files.js';
import { term } from './term.js';
import { draw } from './qr.js';
import { Keys } from './keys.js';
const Screen = window.Screen_, $ = i => document.getElementById(i), enc = new TextEncoder(), dec = new TextDecoder();
const el = (tag, props = {}, ...kids) => { const n = Object.assign(document.createElement(tag), props); n.append(...kids); return n; };
const touch = matchMedia('(pointer:coarse)').matches, mac = /Mac|iPhone|iPad/.test(navigator.platform); document.body.classList.toggle('touch', touch);

/* ---- 只存在这个浏览器里的东西：自己的密钥、已配对的电脑 ---- */
const db = new Promise((ok, no) => { const r = indexedDB.open('hophome', 1); r.onupgradeneeded = () => r.result.createObjectStore('kv'); r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); });
const get = async k => { const d = await db; return new Promise((ok, no) => { const r = d.transaction('kv').objectStore('kv').get(k); r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); }); };
const put = async (k, v) => { const d = await db; return new Promise((ok, no) => { const t = d.transaction('kv', 'readwrite'); t.objectStore('kv').put(v, k); t.oncomplete = ok; t.onerror = () => no(t.error); }); };
let me, pcs = [];
const myName = () => { const u = navigator.userAgent, d = /iPhone/.test(u) ? 'iPhone' : /iPad/.test(u) || (mac && navigator.maxTouchPoints > 1) ? 'iPad' : /Android/.test(u) ? tr('安卓设备') : /Mac/.test(u) ? 'Mac' : /Windows/.test(u) ? tr('Windows 电脑') : tr('Linux 电脑'); return tr('{0} 上的 {1}', d, /Edg\//.test(u) ? 'Edge' : /Firefox/.test(u) ? 'Firefox' : /Chrome|CriOS/.test(u) ? 'Chrome' : 'Safari'); };

let toastT; const toast = s => { $('toast').textContent = s; $('toast').hidden = false; clearTimeout(toastT); toastT = setTimeout(() => $('toast').hidden = true, 4000); };
function state(a, b = '', btns) { $('state').hidden = !a; $('st1').textContent = a || ''; $('st2').textContent = b; $('st3').replaceChildren(...(btns || []).map(([t, f, p]) => el('button', { textContent: t, onclick: f, className: p ? 'pri' : '' }))); document.querySelector('.spin').hidden = !!btns; }
const home = [tr('返回'), () => { state(); leave(); }];

/* 只问事情的小窗口，不挡住正在进行的远程 */
const asks = []; let asking = false;
function dlg(title, fill) { asks.push([title, fill]); if (!asking) nextDlg(); }
function nextDlg() { const q = asks.shift(); asking = !!q; $('dlg').hidden = !q; if (!q) return; const row = el('div', { className: 'row' }), box = el('div'); $('dcard').replaceChildren(el('b', { textContent: q[0] }), box, row); q[1](box, row, nextDlg); row.querySelector('button')?.focus({ preventScroll: true }); $('dcard').scrollTop = 0; }
const btn = (t, f, p) => el('button', { textContent: t, onclick: f, className: p ? 'pri' : '' });

/* 问问中继，电脑在不在。只在看着列表时问；有一台说在就是在，都问不到就不显示 */
const up = new Map();
async function look() {
  if (document.hidden || $('home').hidden || !pcs.length) return; let turn = false;
  await Promise.all(pcs.map(async p => { const a = await Promise.all(p.r.slice(0, 4).map(async u => { try { const r = await fetch(u.replace(/\/$/, '') + '/v1/up/' + encodeURIComponent(p.m), { cache: 'no-store', credentials: 'omit', signal: AbortSignal.timeout(6000) }); return r.ok ? (await r.json()).up : null; } catch { return null; } })), v = a.includes(true) ? true : a.includes(false) ? false : undefined; if (v !== up.get(p.k)) { turn = true; if (v === undefined) up.delete(p.k); else up.set(p.k, v); } }));
  if (turn) list();
}
setInterval(look, 30000); document.addEventListener('visibilitychange', look);

function list() {
  $('empty').hidden = pcs.length > 0; $('invite').hidden = !pcs.some(p => !p.view); $('ios').hidden = kept;
  $('list').replaceChildren(...pcs.map(p => el('div', { className: 'pc' }, el('b', { textContent: p.name }, up.has(p.k) ? el('small', { className: up.get(p.k) ? 'on' : '', textContent: up.get(p.k) ? tr('在线') : tr('不在线') }) : ''), btn(tr('连接'), () => connect(p), 1), el('div', { className: 'more' }, ...(p.no?.includes('files') ? [] : [btn(tr('文件'), () => sheet(p, 'files'))]), ...(p.no?.includes('shell') ? [] : [btn(tr('终端'), () => sheet(p, 'shell'))]), ...(p.view ? [] : [btn(tr('已配对的设备'), () => manage(p))]), btn(tr('改名'), () => rename(p)), btn(tr('移除'), () => forget(p))))));
}
/* 问一个新名字 */
const naming = (title, old, note, done, back) => dlg(title, (box, row, end) => {
  const i = el('input', { value: old, maxLength: 40, ariaLabel: tr('新名字') }), go = async e => { e?.preventDefault(); try { await done(i.value.trim()); end(); back?.(); } catch (x) { toast(line(x.message)); } }, f = el('form', { onsubmit: go }, i); box.append(...(note ? [el('p', { textContent: note })] : []), f); row.append(btn(tr('保存'), go, 1), btn(tr('取消'), () => { end(); back?.(); })); setTimeout(() => i.select());
});
const rename = p => naming(tr('给 {0} 改名', p.name), p.name, tr('只改这个浏览器里显示的名字。留空就用电脑自己的名字。'), async n => { p.nick = n; if (n) p.name = n; await put('pcs', pcs); list(); });
const forget = p => state(tr('移除 {0}？', p.name), tr('只是让这个浏览器忘记它。要让这台设备以后连不上，请在那台电脑或另一台设备上移除它。'), [[tr('移除'), async () => { pcs = pcs.filter(x => x !== p); await put('pcs', pcs); state(); list(); }], [tr('取消'), () => state(), 1]]);

/* 连上一台电脑：先试存下的中继，都找不到时再按名单找 */
async function reach(p, mode = CONNECT, psk = null, early) {
  const go = r => dial(r, p.m, mode, me, unb64(p.k), psk, myName()); let c;
  try { c = await go(p.r); } catch (e) { if (!p.l?.length) throw e; const r = (await find(p.l, p.m).catch(() => [])).filter(x => !p.r.includes(x)); if (!r.length) throw e; c = await go(r); }
  const got = ready(c.s); early?.(c.s); const R = await got; if (c.s.dead) throw new Error(tr('连接断开了，请重试'));
  Object.assign(p, { name: p.nick || R.name || c.info.name || p.name || tr('我的电脑'), view: R.view, no: ['files', 'shell'].filter(k => R[k] === false) }); if (R.relays?.length) p.r = R.relays; p.l = R.lists; if (R.macs) p.w = R.macs;
  if (pcs.includes(p)) { await put('pcs', pcs); list(); } upkeep(c.s, R, p); return { s: c.s, R };
}
/* 保持几条线路：一直试直连，并从另外的中继再接一两条，断掉一条就补上 */
function upkeep(s, R, p) {
  let fixing = false; const has = k => [...s.paths.values()].filter(x => x.kind === k), relays = async () => { if (fixing) return; fixing = true; for (const u of p.r) { if (s.dead || has('relay').length >= 3) break; if (!s.bad.has(u) && !has('relay').some(x => x.url === u)) await more(s, u, p.m).catch(() => { }); } fixing = false; };
  const straight = () => has('direct').length || direct(s, R.stun).catch(() => { }); straight(); relays(); let n = 0, slow = 0; const t = setInterval(() => { relays(); if (++n % 3 === 0) straight(); /* 换了网络以后可能又能直连 */ if (p.l?.length && s.cur?.kind === 'relay' && s.cur.rtt > 60 && n >= slow) { slow = n + 15; near(p.l).then(ns => hop(s, ns, p.r.slice(0, 2), p.m)).catch(() => { }); } }, 20000); s.addEventListener('close', () => clearInterval(t));
  s.addEventListener('signal', e => { if (e.detail.t === 'news') fresh(s, p, e.detail.new); }); if (R.new?.length) fresh(s, p, R.new);
}
const day = t => new Date(t).toLocaleString(zh ? 'zh-CN' : 'en-AU', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' });
/* 有别的设备新配对了：万一二维码被别人拿到，马上就能发现 */
function fresh(s, p, l) { for (const d of l) dlg(tr('{0} 配对了一台新设备', p.name), (box, row, end) => { box.append(el('p', { textContent: `${d.name} · ${day(d.added)}` }), el('p', { textContent: tr('是你自己配对的吗？如果不是，请马上移除它。') })); row.append(btn(tr('是我'), end, 1), btn(tr('不是我，移除它'), async () => { try { await remove(s.dead ? (await reach(p)).s : s, d.id); toast(tr('已移除 {0}', d.name)); end(); } catch (e) { toast(line(e.message)); } })); }); }
const devices = (s, m, want = 'devices') => new Promise((ok, no) => { const t = setTimeout(() => no(new Error(tr(want === 'log' ? '电脑没有响应，可能是版本太旧' : '电脑没有响应'))), 10000); s.addEventListener('signal', function f(e) { if (e.detail.t !== want) return; clearTimeout(t); s.removeEventListener('signal', f); ok(e.detail.list); }); s.signal(m); });
const remove = async (s, id) => { const l = await devices(s, { t: 'remove', device: id }); if (l.some(d => d.id === id)) throw new Error(tr('没有移除成功')); return l; };
/* 那台电脑记下的连接记录，新的在前 */
const WHAT = { 开始: tr('开始'), 结束: tr('结束'), 远程桌面: tr('远程桌面'), 文件传输: tr('文件传输'), 终端: tr('终端'), 配对: tr('已配对'), 移除了设备: tr('移除了设备'), 请另一台设备配对: tr('请另一台设备配对'), 请这台电脑叫醒另一台: tr('请这台电脑叫醒另一台'), 借用网络中转: tr('借用网络中转'), 离开后锁屏: tr('离开后锁屏') };
const records = (p, l, back) => dlg(tr('{0} 的连接记录', p.name), (box, row, end) => {
  box.append(el('p', { textContent: l.length ? tr('最近 {0} 条。记录只存在那台电脑上。', l.length) : tr('还没有记录。') }), ...l.reverse().map(r => el('div', { className: 'dev' }, el('span', {}, el('b', { textContent: r.what.split('：').map(x => WHAT[x] || x).join(zh ? '：' : ': ') }), el('small', { textContent: `${r.name} · ${r.id} · ${day(r.at)}` }))))); row.append(btn(tr('完成'), () => { end(); back(); }, 1));
});
async function manage(p) {
  state(tr('正在连接 {0}…', p.name)); let s, l; try { ({ s } = await reach(p)); l = await devices(s, { t: 'devices' }); state(); } catch (e) { s?.close(); return state(tr('连接没有成功'), line(e.message), [[tr('知道了'), () => state(), 1]]); }
  const show = () => dlg(tr('能连上 {0} 的设备', p.name), (box, row, end) => {
    const draw = x => { l = x;  box.replaceChildren(el('p', { textContent: tr('丢了哪台设备，就在这里移除它，它会马上断开，也不能再连。') }), ...l.map(d => el('div', { className: 'dev' }, el('span', {}, el('b', { textContent: d.name + (d.me ? tr('（这台）') : '') }), el('small', { textContent: (d.view ? tr('只能看') + ' · ' : '') + tr('{0} 配对', day(d.added)) })), el('button', { textContent: tr('改名'), onclick: () => { naming(tr('给 {0} 改名', d.name), d.name, '', async n => { if (n) l = await devices(s, { t: 'rename', device: d.id, name: n }); }, show); end(); } }), ...(d.me ? [] : [el('button', { textContent: tr('移除'), onclick: async e => { const b = e.target; if (!b.dataset.sure) { b.dataset.sure = 1; b.textContent = tr('确定移除？'); return; } b.disabled = true; try { draw(await remove(s, d.id)); } catch (x) { toast(line(x.message)); b.disabled = false; } } })])))); };
    draw(l); row.append(btn(tr('完成'), () => { s.close(); end(); }, 1), btn(tr('连接记录'), async () => { try { records(p, await devices(s, { t: 'log' }, 'log'), show); end(); } catch (e) { toast(line(e.message)); } }));
  }); show();
}

/* 文件和终端各用一个单独的会话，不和画面抢线路 */
let sh = null;
async function sheet(p, what, drop) {
  closeSheet(); const mine = sh = {}; $('sheet').hidden = false; $('stitle').textContent = `${tr(what === 'files' ? '文件' : '终端')} · ${p.name}`; $('sbody').className = what; $('sbody').replaceChildren(el('p', { className: 'fnote', textContent: tr('正在连接 {0}…', p.name) }));
  const fail = m => { if (sh !== mine) return; sh.ui?.give?.(new Error(m)); mine.ui = null; $('sbody').classList.remove('off'); $('sline').textContent = ''; $('sbody').replaceChildren(el('p', { className: 'fnote bad', textContent: line(m) }), btn(tr('重试'), () => sheet(p, what), 1)); };
  const link = async () => {
    const { s, R } = await reach(p); if (sh !== mine) { s.close(); return null; } mine.s = s; if (!R[what]) { s.close(); throw Object.assign(new Error('这台电脑没有允许这台设备使用这个功能'), { final: true }); }
    s.addEventListener('close', e => lost(e.detail)); s.addEventListener('paths', () => { if (sh === mine && s.cur) $('sline').textContent = LINE[s.cur.kind]; }); s.signal({ t: what }); return s;
  };
  /* 断线了就自己接上，最多试五分钟；对方不认这台设备了，或线路被动过手脚，就不再试 */
  const lost = async why => {
    if (sh !== mine || mine.ui?.over) return; if (!mine.ui || why === 'tampered') return fail(why === 'tampered' ? '已断开：收到的数据被改动过' : '连接断开了'); mine.ui.lost(); let e, no = 0;
    for (let n = 0, end = Date.now() + 3e5; Date.now() < end; n++) {
      $('sline').textContent = tr('正在重连…'); await new Promise(r => { const t = setTimeout(r, Math.min(1000 * 2 ** n, 10000)); mine.kick = () => { clearTimeout(t); r(); }; }); if (sh !== mine) return;
      try { const s = await link(); if (s && !s.dead) { $('sline').textContent = LINE[s.cur?.kind] || ''; mine.ui.resume(s); } return; } catch (x) { e = x; if (x.final || (x.code === 1 && ++no > 1)) break; /* 没回应可能只是网络差，再确认一次 */ } if (sh !== mine) return;
    }
    fail(e?.message || '连接断开了');
  };
  try { const s = await link(); if (!s) return; const ui = what === 'files' ? new Files($('sbody'), s) : await term($('sbody'), s, touch, toast); if (sh !== mine) return ui.dispose?.(); mine.ui = ui; if (s.dead) return lost(); if (drop) ui.drop(await drop); } catch (e) { fail(e.message); }
}
function closeSheet() { const x = sh; sh = null; $('sheet').hidden = true; $('sbody').replaceChildren(); $('sline').textContent = ''; x?.kick?.(); x?.ui?.give?.(new Error('已取消')); x?.ui?.bye?.(); x?.ui?.dispose?.(); if (x?.s) setTimeout(() => x.s.close(), x.ui?.bye ? 300 : 0); /* 等最后一句发出去 */ }
document.addEventListener('visibilitychange', () => { if (!document.hidden) sh?.kick?.(); });
$('sclose').onclick = () => sh?.ui?.busy ? dlg(tr('还有文件没传完'), (box, row, end) => { box.append(el('p', { textContent: tr('现在关掉会中断它们。') })); row.append(btn(tr('继续传'), end, 1), btn(tr('关掉'), () => { end(); closeSheet(); })); }) : closeSheet();

const parse = l => JSON.parse(dec.decode(unb64(new URL(l).hash.slice(1).replace(/^p=/, '')))), good = p => { if (p.v !== 1 || unb64(p.k).length !== 32 || unb64(p.s).length !== 32 || !p.r.length) throw 0; return p; };
/* iPhone 和 iPad 上的网页太久没打开，系统会清掉它存的东西；放到主屏幕的不会。但主屏幕里的那份是分开存的，要在那里配对 */
const ios = /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Mac/.test(navigator.platform) && navigator.maxTouchPoints > 1), kept = !ios || navigator.standalone;
const HOME = tr('太久没打开时，Safari 可能会清掉这次配对。想一直用，请点「分享 → 添加到主屏幕」，从主屏幕打开它，再把「让另一台设备也能连」给出的链接粘贴进去。');
async function join(p) { const pc = { k: p.k, m: p.m, r: p.r, l: p.l }, { s } = await reach(pc, PAIR, unb64(p.s)); pcs = pcs.filter(x => x.k !== p.k).concat(pc); await put('pcs', pcs); navigator.storage?.persist?.(); s.close(); list(); return pc; }
/* 一个链接里有几台电脑，逐台配对 */
async function joinAll(ps) {
  const ok = [], no = []; state(tr('正在配对…')); for (const p of ps) try { ok.push((await join(p)).name); } catch (e) { no.push(line(e.message)); }
  state(ok.length ? tr('已配对 {0}', ok.join(zh ? '、' : ', ')) : tr('配对没有成功'), no.length ? tr('有 {0} 台没有成功：{1}', no.length, no[0]) : '', [[tr('知道了'), () => state(), 1]]);
}
/* 人不在电脑旁边，也能让自己的另一台设备连上所有电脑 */
async function invite() {
  const mine = connect.id = {}, ok = [], no = [], all = pcs.filter(p => !p.view); state(tr('正在向 {0} 台电脑要配对链接…', all.length), '', undefined);
  await Promise.all(all.map(async p => { let s; try { ({ s } = await reach(p)); const got = new Promise((y, n) => { const t = setTimeout(() => n(new Error(tr('电脑没有响应，可能是版本太旧'))), 10000); s.addEventListener('signal', e => { if (e.detail.t === 'invite') { clearTimeout(t); y(e.detail.link); } }); s.addEventListener('close', () => n(new Error(tr('连接断开了，请重试')))); }); s.signal({ t: 'invite' }); ok.push([p, await got]); } catch (e) { no.push(p.name + ': ' + line(e.message)); } finally { s?.close(); } }));
  if (connect.id !== mine) return; state(); if (!ok.length) return state(tr('没有要到链接'), no[0] || '', [[tr('知道了'), () => state(), 1]]);
  const each = ok.map(([, l]) => parse(l)), at = ['localhost', '127.0.0.1'].includes(location.hostname) ? ok[0][1].split('#')[0] : location.origin + location.pathname, link = at + '#p=' + b64(enc.encode(JSON.stringify(each.length === 1 ? each[0] : { v: 1, a: each })));
  dlg(tr('让另一台设备也能连'), (box, row, end) => {
    box.append(el('p', { textContent: tr('用另一台设备扫码，或把链接复制过去打开。只能用一次，10 分钟内有效。只给自己的设备用：拿到它的人就能连上这些电脑。') }), draw(link) || el('p', { textContent: tr('电脑太多，二维码放不下，请复制链接。') }), el('p', { textContent: tr('包含：{0}', ok.map(([p]) => p.name).join(zh ? '、' : ', ')) }), ...(no.length ? [el('p', { className: 'bad', textContent: tr('没有包含：{0}', no.join('; ')) })] : []));
    row.append(btn(tr('复制链接'), () => navigator.clipboard.writeText(link).then(() => toast(tr('已复制到这台设备')), () => { })), btn(tr('完成'), end, 1));
  });
}
async function pair(link) {
  let p; try { p = parse(link); if (p.v === 1 && Array.isArray(p.a) && p.a.length && p.a.length <= 32) return joinAll(p.a.map(good)); good(p); } catch { return state(tr('这不是有效的配对链接'), tr('请在电脑上运行 hophome pair 重新生成。'), [[tr('知道了'), () => state(), 1]]); }
  if (p.t) return help(p); state(tr('正在配对…'));
  try {
    const pc = await join(p); state(tr('已配对 {0}', pc.name), ios ? HOME : tr('以后点一下就能连接。建议再配对一台设备备用：这台丢了，还能用另一台连上去，并移除丢掉的那台。'), [[tr('现在连接'), () => connect(pc), 1], [tr('稍后'), () => state()]]);
  } catch (e) { state(tr('配对没有成功'), line(e.message), [[tr('知道了'), () => state(), 1]]); }
}
/* 临时协助：用完就断，两边都不保存 */
async function help(p) {
  const pc = { k: p.k, m: p.m, r: p.r, l: p.l, temp: true }; state(tr('正在等对方同意…'), tr('请对方在自己的电脑上确认。'), [home]); const mine = connect.id = {}; now = pc; bye = false;
  try { const c = await reach(pc, PAIR, unb64(p.s)); if (connect.id !== mine) return c.s.close(); desk(c.s, c.R, pc); } catch (e) { if (connect.id === mine) state(tr('没有连上'), tr('对方可能没有同意，或者链接已经失效。'), [home]); }
}
const ready = s => new Promise((ok, no) => { s.addEventListener('signal', e => e.detail.t === 'ready' && ok(e.detail)); s.addEventListener('close', () => no(new Error(tr('连接断开了，请重试')))); });

/* ---- 远程桌面 ---- */
let S = null, R = {}, now = null, scr, info = {}, tries = 0, bye = true, bad = [], tier = localStorage.getItem('hop_tier') || 'balanced', shapes = {}, shape = null, rpos = { x: 0, y: 0 }, helpers = [], retryT;
const send = (m, s = S) => s?.send(new Uint8Array([2, ...enc.encode(JSON.stringify(m))]));
async function connect(p) {
  clearTimeout(retryT); now = p; bye = false; state(tr('正在连接 {0}…', p.name)); const mine = connect.id = {}; let c;
  try { c = await reach(p, CONNECT, null, begin); if (connect.id !== mine || bye) return c.s.close(); } catch (e) { if (connect.id !== mine || bye) return; if (tries && tries < 8 && !e.final) return again(line(e.message)); return down(p, e); }
  desk(c.s, c.R, p);
}
/* 没连上。电脑不在线时多半是睡着了：同一个网络里有自己的另一台电脑，就能请它叫醒 */
function down(p, e) {
  const off = e.code === 4404, wake = off && p.w?.length && pcs.some(x => x !== p && !x.view);
  state(tr('连接没有成功'), off ? tr('{0}。它可能关机、睡眠或断网了。', line(e.message)) : line(e.message), [[tr('重试'), () => connect(p), 1], ...(wake ? [[tr('叫醒它'), () => rouse(p)]] : []), home]);
}
async function rouse(p) {
  const mine = connect.id = {}, asked = []; state(tr('正在请别的电脑叫醒 {0}…', p.name), '', [home]);
  await Promise.all(pcs.filter(x => x !== p && !x.view).map(async x => { let s; try { let R; ({ s, R } = await reach(x)); if (!R.wake) return; const got = signalOf(s, m => m.t === 'woke', 8000); s.signal({ t: 'wake', macs: p.w }); if ((await got).ok) asked.push(x.name); } catch { } finally { s?.close(); } }));
  if (connect.id !== mine) return; if (!asked.length) return state(tr('没有叫醒'), tr('别的电脑都不在线，或没有允许中转'), [home]);
  for (let i = 0; i < 12; i++) { state(tr('正在等 {0} 醒来…', p.name), tr('已请 {0} 发出唤醒信号。最多等一分半钟。', asked.join(zh ? '、' : ', ')), [home]); await new Promise(r => setTimeout(r, 5000)); if (connect.id !== mine) return; try { const c = await reach(p, CONNECT, null, begin); if (connect.id !== mine) return c.s.close(); now = p; bye = false; return desk(c.s, c.R, p); } catch { } if (connect.id !== mine) return; }
  state(tr('没有等到它醒来'), tr('要叫醒它，两台电脑要在同一个网络里，它还要插着网线，并在主板和系统设置里打开「网络唤醒」。'), [[tr('再试一次'), () => rouse(p), 1], home]);
}
/* 不等电脑先介绍自己就要画面，少等一个来回，离得远时能感觉到。画面可能先到，先存着 */
function begin(s) { s.held = []; s.onmessage = b => s.held.push(b); s.signal({ t: 'desktop' }); hello(s); }
function desk(s, r, p) {
  info = {}; shut = false; shapes = {}; shape = null; S = s; R = r; $('home').hidden = true; $('view').hidden = false; s.onmessage = onmsg; s.addEventListener('paths', lines); $('dfiles').hidden = !R.files; $('dterm').hidden = !R.shell; $('snd').hidden = !!p.temp; $('lock').hidden = !r.lock; lockUp(); awake();
  s.addEventListener('close', e => { if (S !== s) return; S = null; helpers.forEach(h => h.close()); helpers = []; if (bye) return; if (e.detail === 'tampered') return state(tr('已断开：收到的数据被改动过'), tr('可能有人在线路上动手脚。请换一台中继，或换个网络再试。'), [home]); if (p.temp) return state(tr('协助已经结束'), '', [home]); again(tr('连接断开了')); });
  state(tr('正在打开 {0} 的画面…', p.name)); if (s.held) s.held.splice(0).forEach(onmsg); else { s.signal({ t: 'desktop' }); hello(); } if (snd.on) send({ t: 'sound', on: true });
  setTimeout(() => { if (!p.temp && S === s && ![...s.paths.values()].some(x => x.kind === 'direct')) viaOwn(true); }, 8000);
  if (!touch) $('ime').focus({ preventScroll: true }); else { keys.build(R.os); if (!R.view && !localStorage.getItem('hop_tip')) { localStorage.setItem('hop_tip', '1'); $('panel').hidden = true; gestures(); } }
  $('kbd').hidden = $('gest').hidden = !touch || !!R.view; room();
}
function again(why) { tries++; const n = Math.min(1 + tries, 8); state(why, tr('{0} 秒后自动重连', n), [[tr('立即重连'), () => connect(now), 1], home]); retryT = setTimeout(() => connect(now), n * 1000); }
/* 离开时锁屏，按电脑记住 */
const lockUp = () => { $('lock').setAttribute('aria-pressed', !!now?.lock); if (R.lock) S?.signal({ t: 'lock', on: !!now?.lock }); };
/* 看着画面时，手机和笔记本不要自己熄屏 */
let lit = null; const awake = async () => { try { if (S && !document.hidden) { if (!lit || lit.released) lit = await navigator.wakeLock?.request('screen'); if (!S) awake(); } else { const l = lit; lit = null; await l?.release(); } } catch { } };
document.addEventListener('visibilitychange', () => awake());
/* 全屏时，Alt+Tab、Win 这些平时被系统拿走的键也发给远程。Chrome 和 Edge 支持，会提示长按 Esc 退出 */
document.addEventListener('fullscreenchange', () => document.fullscreenElement ? navigator.keyboard?.lock?.().catch(() => { }) : navigator.keyboard?.unlock?.());
function leave() { bye = true; connect.id = null; sound(false); clearTimeout(retryT); tries = 0; const s = S; S = null; if (s && R.lock && now?.lock) { s.signal({ t: 'bye' }); setTimeout(() => s.close(), 300); } else s?.close(); awake(); helpers.forEach(h => h.close()); helpers = []; scr.close(); $('view').hidden = true; $('panel').hidden = true; $('home').hidden = false; look(); if (document.fullscreenElement) document.exitFullscreen(); }

/* 借自己另一台电脑的网络。只在直连不通时自动试，也可以手动试 */
async function viaOwn(auto) {
  const s = S; if (!s || [...s.paths.values()].some(x => x.kind === 'own')) return; const others = pcs.filter(p => p.k !== now.k); if (!others.length) return auto || toast(tr('还没有配对别的电脑'));
  for (const p of others.slice(0, 3)) try { const { s: h, R: r } = await reach(p); /* 它自己也会去直连，中继断了，借路也不受影响 */ if (S !== s) return h.close(); if (!r.bridge) { h.close(); continue; } helpers.push(h); await own(s, h, r.stun); return auto || toast(tr('正在试经 {0} 中转', p.name)); } catch { }
  if (!auto) toast(tr('别的电脑都不在线，或没有允许中转'));
}

const LINE = { direct: tr('直连'), own: tr('经自己的电脑'), relay: tr('经中继'), hop: tr('经两台中继') };
function lines() {
  if (!S?.cur) return; const c = S.cur; $('line').textContent = LINE[c.kind] + (c.rtt ? ` ${Math.round(c.rtt)} ms` : ''); if ($('panel').dataset.k !== 'line' || $('panel').hidden) return;
  const ps = [...S.paths.values()].sort((a, b) => S.score(a) - S.score(b)), rel = ps.find(p => p.kind === 'relay' && p.rtt), save = c.kind !== 'relay' && rel && c.rtt ? Math.round(rel.rtt - c.rtt) : 0;
  $('panel').replaceChildren(el('p', { textContent: save > 0 ? tr('现在走「{0}」，比经中继快 {1} ms。', LINE[c.kind], save) : tr('现在走「{0}」。', LINE[c.kind]) }), el('table', {}, ...ps.map(p => el('tr', { className: p === c ? 'on' : '' }, el('td', { textContent: LINE[p.kind] + (p.url ? ' · ' + new URL(p.url).host : '') + (p.to ? ' → ' + new URL(p.to).host : '') }), el('td', { textContent: p.rtt ? Math.round(p.rtt) + ' ms' : tr('正在测') })))), el('button', { textContent: tr('试试经我的另一台电脑'), hidden: !!now?.temp, onclick: () => viaOwn(false) }));
}
function panel(k, fill) { const p = $('panel'); if (!p.hidden && p.dataset.k === k) { p.hidden = true; return; } p.dataset.k = k; p.hidden = false; $('line').setAttribute('aria-expanded', k === 'line'); fill(); }
$('line').onclick = () => panel('line', lines); $('bye').onclick = () => { state(); leave(); }; $('lock').onclick = () => { now.lock = !now.lock; lockUp(); put('pcs', pcs); toast(now.lock ? tr('断开时会锁上那台电脑；掉线一分钟没接上，也会锁') : tr('断开后不锁屏')); }; $('fs').onclick = () => document.fullscreenElement ? document.exitFullscreen() : $('view').requestFullscreen?.().catch(() => { });
$('q').onclick = () => panel('q', () => $('panel').replaceChildren(el('p', { textContent: tr('画质') }), el('div', { className: 'row' }, ...[['saver', tr('省流量')], ['balanced', tr('均衡')], ['sharp', tr('清晰')]].map(([v, t]) => el('button', { textContent: t, className: v === tier ? 'pri' : '', onclick: () => { tier = v; localStorage.setItem('hop_tier', v); send({ t: 'set', tier }); $('panel').hidden = true; } })))));
$('dfiles').onclick = () => sheet(now, 'files'); $('dterm').onclick = () => sheet(now, 'shell');
const snd = new Sound(); snd.on = false; snd.onblocked = () => { if (!snd.told) { snd.told = 1; toast(tr('点一下画面就有声音')); } };
async function sound(on) { snd.on = on; $('snd').setAttribute('aria-pressed', on); if (!on) { snd.stop(); return send({ t: 'sound', on }); } snd.told = 0; snd.start(); if (!('AudioDecoder' in window) && !await Sound.soft()) { toast(tr('这个浏览器放不了声音')); return sound(false); } send({ t: 'sound', on }); }
$('sas').onclick = () => send({ t: 'sas' }); $('snd').onclick = () => sound(!snd.on); $('disp').onclick = () => { const n = info.displays.length, i = info.display + 1 >= n ? 0 : info.display + 1; send({ t: 'display', i }); };

async function hello(s = S) {
  let L = (await Screen.codecs()).filter(c => !bad.includes(c)); if (!Screen.hw && L[0] === 'av1-420' && ((tier !== 'saver' && L.includes('vp9-444')) || !await scr.prep())) L = L.slice(1);
  send({ t: 'hello', codecs: L, soft: !Screen.hw && L[0] === 'av1-420', tier, fps: 30 }, s);
}
let shut = false; let kf = 0; const askKey = () => { if (Date.now() - kf > 600) { kf = Date.now(); send({ t: 'kf' }); } };
function onmsg(b) {
  if (b[0] === 1) { if (scr.video(b) === false) askKey(); return; } if (b[0] === 3) return snd.feed(b); if (b[0] !== 2) return;
  const m = JSON.parse(dec.decode(b.subarray(1)));
  switch (m.t) {
    case 'info': info = m; scr.info(m); tries = 0; if (!shut) state(); $('disp').hidden = !(m.displays?.length > 1); $('sas').hidden = !m.sas || !can(); Z = { s: 1, x: 0, y: 0 }; place(); break;
    case 'cursor': if (m.png) shapes[m.id] = m; shape = shapes[m.id] || shape; pointer(); break;
    case 'cur': rpos = m; pointer(); break;
    case 'clip': last = m.s; navigator.clipboard?.writeText(m.s).then(() => toast(tr('已复制到这台设备')), () => { pend = m.s; }); break;
    case 'cimg': { const i = new Blob([unb64(m.png.replace(/=+$/, ''))], { type: 'image/png' }); if (window.ClipboardItem) navigator.clipboard?.write([new ClipboardItem({ 'image/png': i })]).then(() => toast(tr('图片已复制到这台设备')), () => { }); break; }
    case 'shut': shut = m.on; if (shut) state(tr('电脑锁屏了，或正在等管理员确认'), tr('这时画面和键鼠都用不了，要有人在电脑前处理。想以后锁屏时也能连，请在那台电脑上用管理员身份运行：hophome install -system'), [home]); else state(); break;
    case 'err': state(tr('暂时取不到画面'), line(m.m)); break;
    case 'nosound': toast(tr('没有声音：{0}', line(m.m))); sound(false); break;
  }
}
/* 浏览器只允许在操作时写剪贴板：没写成的，等下一次点击或按键再写 */
let pend = null, last = ''; for (const n of ['pointerup', 'keydown']) addEventListener(n, () => { if (pend !== null) { const s = pend; pend = null; navigator.clipboard?.writeText(s).then(() => toast(tr('已复制到这台设备')), () => { }); } }, true);

/* 摆放：完整显示为 1 倍，可以放大后平移 */
let Z = { s: 1, x: 0, y: 0 }, k = 1, top = 0, tall = 0; /* top 和 tall 是没被手机键盘挡住的那一段 */
/* 键盘弹出或收起：快捷键栏贴着键盘，画面大小不变，只往上让，光标始终看得见 */
function room() {
  if (!touch || $('view').hidden) return; const v = visualViewport, all = $('view').clientHeight, s = $('view').style; top = v ? Math.max(0, v.offsetTop) : 0; const h = v ? Math.min(all, v.height) : all;
  s.setProperty('--top', top + 'px'); s.setProperty('--low', Math.max(0, all - top - h) + 'px'); tall = h - ($('keys').hidden ? 0 : $('keys').offsetHeight); place(); follow();
}
function follow() { if (!info.w) return; const p = vc || rpos, X = Z.x + p.x * k, Y = Z.y + p.y * k, e = 60, lo = top + e, hi = top + (tall || innerHeight) - e; if (X < e) Z.x += e - X; if (X > innerWidth - e) Z.x -= X - innerWidth + e; if (Y < lo) Z.y += lo - Y; if (Y > hi) Z.y -= Y - hi; place(); }
function place() {
  if (!info.w) return; const W = innerWidth, H = touch ? $('view').clientHeight : innerHeight, d = devicePixelRatio || 1; let f = Math.min(W / info.w, H / info.h); if (f > 1 / d && f < 1.12 / d) f = 1 / d; k = f * Z.s; const w = info.w * k, h = info.h * k;
  Z.x = w <= W ? (W - w) / 2 : Math.min(0, Math.max(W - w, Z.x)); const V = tall && tall < H ? tall : H, t = V < H ? top : 0; Z.y = h <= V ? t + (V - h) / 2 : Math.min(t, Math.max(t + V - h, Z.y)); $('cv').style.transform = `translate(${Z.x}px,${Z.y}px) scale(${k})`; pointer();
}
function pointer() {
  const r = $('rc'), c = $('cv'); if (!shape) return; const src = 'data:image/png;base64,' + shape.png;
  if (!touch && !R.view) { r.hidden = true; c.style.cursor = shape.w <= 128 && shape.h <= 128 ? `url(${src}) ${shape.hx} ${shape.hy}, default` : 'default'; return; }
  const p = vc || rpos, z = Math.max(k, .6); r.hidden = rpos.v === false && !vc; if (r.src !== src) r.src = src; r.style.transform = `translate(${Z.x + p.x * k - shape.hx * z}px,${Z.y + p.y * k - shape.hy * z}px) scale(${z})`;
}
addEventListener('resize', place); visualViewport?.addEventListener('resize', room); visualViewport?.addEventListener('scroll', room); document.addEventListener('visibilitychange', () => { send({ t: 'vis', on: !document.hidden }); });
const can = () => S && info.w && !R.view, at = (x, y) => ({ x: Math.max(0, Math.min(info.w - 1, Math.round((x - Z.x) / k))), y: Math.max(0, Math.min(info.h - 1, Math.round((y - Z.y) / k))) });

/* 鼠标。移动每一帧最多发一次 */
const cv = $('cv'); let mv = null, wx = 0, wy = 0, raf = 0;
const flush = () => { raf = 0; if (mv) send({ t: 'mm', ...mv }); mv = null; if (Math.abs(wx) >= 1 || Math.abs(wy) >= 1) { send({ t: 'wheel', x: Math.round(wx), y: Math.round(wy) }); wx = wy = 0; } }, soon = () => raf ||= requestAnimationFrame(flush);
cv.addEventListener('pointermove', e => { if (e.pointerType === 'touch' || !can()) return; mv = at(e.clientX, e.clientY); soon(); });
cv.addEventListener('pointerdown', e => { if (e.pointerType === 'touch') return; $('panel').hidden = true; if (!can()) return; e.preventDefault(); $('ime').focus({ preventScroll: true }); cv.setPointerCapture(e.pointerId); flush(); send({ t: 'mb', b: e.button, d: true, ...at(e.clientX, e.clientY) }); });
cv.addEventListener('pointerup', e => { if (e.pointerType === 'touch' || !can()) return; flush(); send({ t: 'mb', b: e.button, d: false, ...at(e.clientX, e.clientY) }); });
cv.addEventListener('contextmenu', e => e.preventDefault()); cv.addEventListener('auxclick', e => e.preventDefault());
cv.addEventListener('wheel', e => { e.preventDefault(); if (!can()) return; const u = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? 400 : 1.2; wx += e.deltaX * u; wy -= e.deltaY * u; soon(); }, { passive: false });

const away = () => !$('state').hidden || !$('sheet').hidden || !$('dlg').hidden; /* 正在别的窗口里打字 */
/* 键盘。Mac 上的 ⌘ 当 Ctrl 用；粘贴前先把这台设备的剪贴板送过去 */
const code = c => mac && R.os !== 'darwin' ? c.replace('Meta', 'Control') : c, ime = $('ime');
addEventListener('keydown', e => {
  if (!can() || $('view').hidden || e.isComposing || !e.code || e.code === 'Unidentified' || away()) return; if (touch && e.target === ime && e.key.length === 1 && !e.ctrlKey && !e.metaKey) return;
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.code === 'KeyV') return; /* 等 paste 事件 */
  if (keys.on.size && !/^(Control|Alt|Shift|Meta)/.test(e.code)) { e.preventDefault(); return keys.tap(code(e.code)); }
  e.preventDefault(); send({ t: 'key', c: code(e.code), d: true });
}, true);
addEventListener('keyup', e => { if (!can() || away() || !e.code || (touch && e.target === ime && e.key.length === 1)) return; send({ t: 'key', c: code(e.code), d: false }); }, true);
addEventListener('paste', e => { if (!can() || $('view').hidden || away()) return; e.preventDefault(); const s = e.clipboardData.getData('text/plain'); if (!s && e.clipboardData.files?.length) return give(e.clipboardData); /* 从办公软件复制的文字会带一张图，那种仍然当文字 */ if (s && s !== last) { last = s; send({ t: 'clip', s }); } setTimeout(() => { send({ t: 'key', c: 'KeyV', d: true }); send({ t: 'key', c: 'KeyV', d: false }); }, s ? 120 : 0); });
addEventListener('blur', () => can() && send({ t: 'up' }));
/* 输入框里一直垫着一个看不见的字：有的手机键盘不报退格键，只能从它被删掉看出来 */
const PAD = '\u200b', keys = new Keys($('keys'), (c, d) => can() && send({ t: 'key', c, d }), pasteHere);
const refill = () => { ime.value = touch ? PAD : ''; ime.setSelectionRange?.(9, 9); };
const typed = () => { const v = ime.value, s = v.replaceAll(PAD, ''); refill(); if (!can()) return; if (s) keys.type(s) || send({ t: 'text', s }); else if (touch && !v) keys.tap('Backspace'); };
ime.addEventListener('focus', () => { if (!touch || !can()) return; refill(); $('keys').hidden = false; room(); }); ime.addEventListener('blur', () => { $('keys').hidden = true; keys.on.clear(); keys.show(); room(); });
async function pasteHere() {
  let s; try { s = await navigator.clipboard.readText(); } catch { return toast(tr('这个浏览器不让读取剪贴板，请在系统弹出的提示里允许')); } if (!can()) return; if (!s) return toast(tr('这台设备上没有复制过文字'));
  last = s; send({ t: 'clip', s }); const c = R.os === 'darwin' ? 'MetaLeft' : 'ControlLeft'; setTimeout(() => { for (const [k, d] of [[c, true], ['KeyV', true], ['KeyV', false], [c, false]]) send({ t: 'key', c: k, d }); }, 150);
} ime.addEventListener('input', e => { if (!e.isComposing) typed(); }); ime.addEventListener('compositionend', typed);
$('kbd').onpointerdown = e => e.preventDefault(); $('kbd').onclick = () => document.activeElement === ime ? ime.blur() : ime.focus({ preventScroll: true });

/* 触屏有两种用法，长按都是右键：
   触控板：滑动移动光标，点一下是单击，两指点是右键，两指滑是滚动，捏合是缩放，点一下马上按住拖是拖动
   直接点：点哪里就是哪里，滑动是滚动，长按后拖是拖动，两指移动和放大画面 */
let direct_ = localStorage.getItem('hop_touch') === 'direct';
function gestures() {
  panel('gest', () => { const say = direct_ ? tr('点哪里就是哪里。滑动是滚动，长按是右键，长按后再拖是拖动，两指放大和移动画面。') : tr('手指当触控板用。滑动移动光标，点一下是单击，长按或两指点是右键，两指滑动是滚动，捏合是缩放，点一下马上按住再拖是拖动。');
    $('panel').replaceChildren(el('p', { textContent: say }), el('div', { className: 'row' }, ...[[false, tr('触控板')], [true, tr('直接点')]].map(([v, t]) => el('button', { textContent: t, className: v === direct_ ? 'pri' : '', onclick: () => { direct_ = v; localStorage.setItem('hop_touch', v ? 'direct' : ''); $('panel').hidden = true; gestures(); } })), btn(tr('知道了'), () => { $('panel').hidden = true; }))); });
}
$('gest').onclick = gestures;
let vc = null; const T = new Map(); let g = null, tapAt = 0;
const press = (b, d) => send({ t: 'mb', b, d, x: Math.round(vc.x), y: Math.round(vc.y) }), tap = b => keys.with(() => { press(b, true); press(b, false); }), here = e => { vc = at(e.x, e.y); pointer(); }, two = () => { const [a, b] = [...T.values()]; return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) }; };
/* 把文件拖到画面上，或在这里粘贴文件，就传到那台电脑的「下载」 */
const give = t => { if (!S || !R.files) return toast(tr('没有允许这台设备传文件')); if (sh?.ui?.busy) return toast(tr('还有文件没传完')); sheet(now, 'files', dropped(t)); };
$('view').addEventListener('dragover', e => e.preventDefault()); $('view').addEventListener('drop', e => { e.preventDefault(); if (e.dataTransfer.types.includes('Files')) give(e.dataTransfer); });
$('stage').addEventListener('pointerdown', e => {
  if (e.pointerType !== 'touch') return; e.preventDefault(); $('panel').hidden = true; if (!info.w) return; vc ||= { x: rpos.x || info.w / 2, y: rpos.y || info.h / 2 }; T.set(e.pointerId, { x: e.clientX, y: e.clientY });
  if (T.size === 1) {
    const s = g = { t: Date.now(), m: 0, n: 1, x: e.clientX, y: e.clientY, drag: !direct_ && Date.now() - tapAt < 280 }; if (g.drag && can()) press(0, true);
    else setTimeout(() => { if (g !== s || s.n !== 1 || s.m >= 6 || !can()) return; s.hold = true; if (direct_) here(s); navigator.vibrate?.(15); }, 500);
  } else if (T.size === 2 && g && !g.drag) { g.n = 2; g.p = two(); g.z = Z.s; }
});
$('stage').addEventListener('pointermove', e => {
  const p = T.get(e.pointerId); if (!p || !g) return; const dx = e.clientX - p.x, dy = e.clientY - p.y; p.x = e.clientX; p.y = e.clientY; g.m += Math.hypot(dx, dy); if (g.m < 6) return;
  if (T.size === 1 && g.n === 1 && direct_) {
    if (!can()) return; if (g.hold && !g.drag) { g.drag = true; press(0, true); } if (g.drag) { vc = at(e.clientX, e.clientY); pointer(); mv = { x: Math.round(vc.x), y: Math.round(vc.y) }; } else { if (!g.act) { here(g); send({ t: 'mm', x: Math.round(vc.x), y: Math.round(vc.y) }); g.act = 'scroll'; } wx -= dx * 2; wy += dy * 2; } soon();
  } else if (T.size === 1 && g.n === 1) {
    g.hold = false;
    const f = (1 + Math.min(1.8, Math.hypot(dx, dy) / 12)) / Math.max(k, .22); vc = { x: Math.max(0, Math.min(info.w - 1, vc.x + dx * f)), y: Math.max(0, Math.min(info.h - 1, vc.y + dy * f)) }; if (can()) { mv = { x: Math.round(vc.x), y: Math.round(vc.y) }; soon(); }
    follow();
  } else if (T.size === 2 && g.p) {
    const c = two(), q = g.q || g.p; if (!g.act) { const dd = Math.abs(c.d - g.p.d), mm = Math.hypot(c.x - g.p.x, c.y - g.p.y); if (dd < 16 && mm < 12) return; g.act = dd > mm * .8 ? 'zoom' : 'scroll'; }
    if (g.act === 'zoom' || direct_) { const a = { x: (q.x - Z.x) / k, y: (q.y - Z.y) / k }, f = k / Z.s; Z.s = Math.max(1, Math.min(6, g.z * c.d / g.p.d)); Z.x = c.x - a.x * f * Z.s; Z.y = c.y - a.y * f * Z.s; place(); } else if (can()) { wx -= (c.x - q.x) * 2; wy += (c.y - q.y) * 2; soon(); } g.q = c;
  }
});
const lift = e => {
  if (!T.delete(e.pointerId) || !g || T.size) return; const s = g; g = null; if (!can()) return; flush();
  if (s.drag) { press(0, false); tapAt = 0; return; } if (s.act || s.m > 14 || e.type === 'pointercancel' || (!s.hold && Date.now() - s.t > 500)) return; const b = s.n === 2 || s.hold ? 2 : 0; if (direct_) here(s); tap(b); tapAt = b ? 0 : Date.now();
};
$('stage').addEventListener('pointerup', lift); $('stage').addEventListener('pointercancel', lift);

/* ---- 启动 ---- */
page(); $('lang').textContent = zh ? 'English' : '中文'; $('lang').onclick = () => setLang(zh ? 'en' : 'zh');
$('fs').hidden = !document.documentElement.requestFullscreen;
scr = new Screen(cv); scr.onframe = s => send({ t: 'ack', s }); scr.onslow = () => { bad.push('av1-420'); hello(); }; scr.onerror = e => { console.warn(e); if (info.name && info.name !== 'jpeg' && (scr.fails = (scr.fails || 0) + 1) >= 2) { bad.push(info.name); scr.fails = 0; } hello(); };
$('invite').onclick = invite; $('ios').textContent = HOME; $('add').onsubmit = e => { e.preventDefault(); const v = $('link').value.trim(); $('link').value = ''; pair(v); };
const fromHash = () => { if (location.hash.startsWith('#p=')) { const l = location.href; history.replaceState(null, '', location.pathname); pair(l); } }; /* 口令用过就从地址栏去掉 */
(async () => {
  try { if (!window.isSecureContext) throw new Error(tr('请用 https:// 打开')); me = await get('me'); if (!me) { me = await newKey(); await put('me', me); } pcs = await get('pcs') || []; } catch (e) { return state(tr('这个浏览器用不了'), /X25519|Algorithm|Unrecognized/i.test(e.message + e.name) || e.name === 'NotSupportedError' ? tr('它不支持需要的加密方式，请更新到最新版。') : e.message, []); }
  list(); look(); fromHash(); addEventListener('hashchange', fromHash);
})();
window.hop = { get s() { return S; }, get info() { return info; }, get pcs() { return pcs; }, get sheet() { return sh; }, get helpers() { return helpers; }, get view() { return !!R.view; }, get snd() { return snd; } }; /* 调试和测试用，拿不到私钥 */

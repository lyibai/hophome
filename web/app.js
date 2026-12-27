import { newKey, b64, unb64 } from './e2e.js';
import { dial, direct, own, CONNECT, PAIR } from './session.js';
const Screen = window.Screen_, $ = i => document.getElementById(i), enc = new TextEncoder(), dec = new TextDecoder();
const el = (tag, props = {}, ...kids) => { const n = Object.assign(document.createElement(tag), props); n.append(...kids); return n; };
const touch = matchMedia('(pointer:coarse)').matches, mac = /Mac|iPhone|iPad/.test(navigator.platform); document.body.classList.toggle('touch', touch);

/* ---- 只存在这个浏览器里的东西：自己的密钥、已配对的电脑 ---- */
const db = new Promise((ok, no) => { const r = indexedDB.open('hophome', 1); r.onupgradeneeded = () => r.result.createObjectStore('kv'); r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); });
const get = async k => { const d = await db; return new Promise((ok, no) => { const r = d.transaction('kv').objectStore('kv').get(k); r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); }); };
const put = async (k, v) => { const d = await db; return new Promise((ok, no) => { const t = d.transaction('kv', 'readwrite'); t.objectStore('kv').put(v, k); t.oncomplete = ok; t.onerror = () => no(t.error); }); };
let me, pcs = [];
const myName = () => { const u = navigator.userAgent, d = /iPhone/.test(u) ? 'iPhone' : /iPad/.test(u) || (mac && navigator.maxTouchPoints > 1) ? 'iPad' : /Android/.test(u) ? '安卓设备' : /Mac/.test(u) ? 'Mac' : /Windows/.test(u) ? 'Windows 电脑' : 'Linux 电脑'; return d + ' 上的' + (/Edg\//.test(u) ? 'Edge' : /Firefox/.test(u) ? 'Firefox' : /Chrome/.test(u) ? 'Chrome' : 'Safari'); };

let toastT; const toast = s => { $('toast').textContent = s; $('toast').hidden = false; clearTimeout(toastT); toastT = setTimeout(() => $('toast').hidden = true, 4000); };
function state(a, b = '', btns) { $('state').hidden = !a; $('st1').textContent = a || ''; $('st2').textContent = b; $('st3').replaceChildren(...(btns || []).map(([t, f, p]) => el('button', { textContent: t, onclick: f, className: p ? 'pri' : '' }))); document.querySelector('.spin').hidden = !!btns; }
const home = ['返回', () => { state(); leave(); }];

function list() {
  $('empty').hidden = pcs.length > 0;
  $('list').replaceChildren(...pcs.map(p => el('div', { className: 'pc' }, el('b', { textContent: p.name }), el('button', { textContent: '移除', onclick: async () => { state('移除 ' + p.name + '？', '这里会忘记它。那台电脑上也请运行 hophome devices 查看，再用 hophome remove 移除这台设备。', [['移除', async () => { pcs = pcs.filter(x => x !== p); await put('pcs', pcs); state(); list(); }], ['取消', () => state(), 1]]); } }), el('button', { textContent: '连接', className: 'pri', onclick: () => connect(p) }))));
}

async function pair(link) {
  let p; try { p = JSON.parse(dec.decode(unb64(new URL(link).hash.slice(1).replace(/^p=/, '')))); if (p.v !== 1 || unb64(p.k).length !== 32 || unb64(p.s).length !== 32 || !p.r.length) throw 0; } catch { return state('这不是有效的配对链接', '请在电脑上运行 hophome pair 重新生成。', [['知道了', () => state(), 1]]); }
  state('正在配对…');
  try {
    const { s, info } = await dial(p.r, p.m, PAIR, me, unb64(p.k), unb64(p.s), myName()), pc = { k: p.k, m: p.m, r: p.r, name: info.name || '我的电脑' };
    await ready(s); pcs = pcs.filter(x => x.k !== p.k).concat(pc); await put('pcs', pcs); navigator.storage?.persist?.(); s.close(); list(); state('已配对 ' + pc.name, '以后点一下就能连接。建议再配对一台设备备用：这台丢了，还能用另一台连上去。', [['现在连接', () => connect(pc), 1], ['稍后', () => state()]]);
  } catch (e) { state('配对没有成功', e.message, [['知道了', () => state(), 1]]); }
}
const ready = s => new Promise((ok, no) => { s.addEventListener('signal', e => e.detail.t === 'ready' && ok(e.detail)); s.addEventListener('close', () => no(new Error('连接断开了，请重试'))); });

/* ---- 远程桌面 ---- */
let S = null, R = {}, now = null, scr, info = {}, tries = 0, bye = true, bad = [], tier = localStorage.getItem('hop_tier') || 'balanced', shapes = {}, shape = null, rpos = { x: 0, y: 0 }, helpers = [], retryT;
const send = m => S?.send(new Uint8Array([2, ...enc.encode(JSON.stringify(m))]));
async function connect(p) {
  clearTimeout(retryT); now = p; bye = false; info = {}; shapes = {}; shape = null; state('正在连接 ' + p.name + '…'); const mine = {}; connect.id = mine;
  let s; try { ({ s } = await dial(p.r, p.m, CONNECT, me, unb64(p.k), null, myName())); if (connect.id !== mine || bye) return s.close(); R = await ready(s); } catch (e) { if (connect.id !== mine || bye) return; if (tries && tries < 8 && !e.final) return again(e.message); return state('连接没有成功', e.message, [['重试', () => connect(p), 1], home]); }
  S = s; $('home').hidden = true; $('view').hidden = false; s.onmessage = onmsg; s.addEventListener('paths', lines);
  s.addEventListener('close', e => { if (S !== s) return; S = null; helpers.forEach(h => h.close()); helpers = []; if (bye) return; if (e.detail === 'tampered') return state('已断开：收到的数据被改动过', '可能有人在线路上动手脚。请换一台中继，或换个网络再试。', [home]); again('连接断开了'); });
  s.signal({ t: 'desktop' }); hello();
  direct(s, R.stun).catch(() => { });
  setTimeout(() => { if (S === s && ![...s.paths.values()].some(x => x.kind === 'direct')) viaOwn(true); }, 8000);
  const redo = setInterval(() => { if (S !== s) return clearInterval(redo); if (![...s.paths.values()].some(x => x.kind === 'direct')) direct(s, R.stun).catch(() => { }); }, 60000); /* 换了网络以后可能又能直连 */
  $('ime').focus({ preventScroll: true });
}
function again(why) { tries++; const n = Math.min(1 + tries, 8); state(why, `${n} 秒后自动重连`, [['立即重连', () => connect(now), 1], home]); retryT = setTimeout(() => connect(now), n * 1000); }
function leave() { bye = true; clearTimeout(retryT); tries = 0; const s = S; S = null; s?.close(); helpers.forEach(h => h.close()); helpers = []; scr.close(); $('view').hidden = true; $('panel').hidden = true; $('home').hidden = false; if (document.fullscreenElement) document.exitFullscreen(); }

/* 借自己另一台电脑的网络。只在直连不通时自动试，也可以手动试 */
async function viaOwn(auto) {
  const s = S; if (!s || [...s.paths.values()].some(x => x.kind === 'own')) return; const others = pcs.filter(p => p.k !== now.k); if (!others.length) return auto || toast('还没有配对别的电脑');
  for (const p of others.slice(0, 3)) try { const { s: h } = await dial(p.r, p.m, CONNECT, me, unb64(p.k), null, myName()); if (S !== s) return h.close(); helpers.push(h); const r = await ready(h); if (!r.bridge) throw 0; await own(s, h, r.stun); direct(h, r.stun).catch(() => { }); /* 中继断了，借路也不受影响 */ return auto || toast('正在试经 ' + p.name + ' 中转'); } catch { }
  if (!auto) toast('别的电脑都不在线，或没有允许中转');
}

const LINE = { direct: '直连', own: '经自己的电脑', relay: '经公共中继' };
function lines() {
  if (!S?.cur) return; const c = S.cur; $('line').textContent = LINE[c.kind] + (c.rtt ? ` ${Math.round(c.rtt)} ms` : ''); if ($('panel').dataset.k !== 'line' || $('panel').hidden) return;
  const ps = [...S.paths.values()].sort((a, b) => S.score(a) - S.score(b)), rel = ps.find(p => p.kind === 'relay' && p.rtt), save = c.kind !== 'relay' && rel && c.rtt ? Math.round(rel.rtt - c.rtt) : 0;
  $('panel').replaceChildren(el('p', { textContent: save > 0 ? `现在走${LINE[c.kind]}，比公共中继快 ${save} ms。` : `现在走${LINE[c.kind]}。` }), el('table', {}, ...ps.map(p => el('tr', { className: p === c ? 'on' : '' }, el('td', { textContent: LINE[p.kind] }), el('td', { textContent: p.rtt ? Math.round(p.rtt) + ' ms' : '正在测' })))), el('button', { textContent: '试试经我的另一台电脑', onclick: () => viaOwn(false) }));
}
function panel(k, fill) { const p = $('panel'); if (!p.hidden && p.dataset.k === k) { p.hidden = true; return; } p.dataset.k = k; p.hidden = false; $('line').setAttribute('aria-expanded', k === 'line'); fill(); }
$('line').onclick = () => panel('line', lines); $('bye').onclick = () => { state(); leave(); }; $('fs').onclick = () => document.fullscreenElement ? document.exitFullscreen() : $('view').requestFullscreen?.().catch(() => { });
$('q').onclick = () => panel('q', () => $('panel').replaceChildren(el('p', { textContent: '画质' }), el('div', { className: 'row' }, ...[['saver', '省流量'], ['balanced', '均衡'], ['sharp', '清晰']].map(([v, t]) => el('button', { textContent: t, className: v === tier ? 'pri' : '', onclick: () => { tier = v; localStorage.setItem('hop_tier', v); send({ t: 'set', tier }); $('panel').hidden = true; } })))));
$('disp').onclick = () => { const n = info.displays.length, i = info.display + 1 >= n ? 0 : info.display + 1; send({ t: 'display', i }); };

async function hello() {
  let L = (await Screen.codecs()).filter(c => !bad.includes(c)); if (!Screen.hw && L[0] === 'av1-420' && ((tier !== 'saver' && L.includes('vp9-444')) || !await scr.prep())) L = L.slice(1);
  send({ t: 'hello', codecs: L, soft: !Screen.hw && L[0] === 'av1-420', tier, fps: 30 });
}
let kf = 0; const askKey = () => { if (Date.now() - kf > 600) { kf = Date.now(); send({ t: 'kf' }); } };
function onmsg(b) {
  if (b[0] === 1) { if (scr.video(b) === false) askKey(); return; } if (b[0] !== 2) return;
  const m = JSON.parse(dec.decode(b.subarray(1)));
  switch (m.t) {
    case 'info': info = m; scr.info(m); tries = 0; state(); $('disp').hidden = !(m.displays?.length > 1); Z = { s: 1, x: 0, y: 0 }; place(); break;
    case 'cursor': if (m.png) shapes[m.id] = m; shape = shapes[m.id] || shape; pointer(); break;
    case 'cur': rpos = m; pointer(); break;
    case 'clip': last = m.s; navigator.clipboard?.writeText(m.s).then(() => toast('已复制到这台设备'), () => { pend = m.s; }); break;
    case 'cimg': { const i = new Blob([unb64(m.png.replace(/=+$/, ''))], { type: 'image/png' }); if (window.ClipboardItem) navigator.clipboard?.write([new ClipboardItem({ 'image/png': i })]).then(() => toast('图片已复制到这台设备'), () => { }); break; }
    case 'err': state('暂时取不到画面', m.m); break;
  }
}
/* 浏览器只允许在操作时写剪贴板：没写成的，等下一次点击或按键再写 */
let pend = null, last = ''; for (const n of ['pointerup', 'keydown']) addEventListener(n, () => { if (pend !== null) { const s = pend; pend = null; navigator.clipboard?.writeText(s).then(() => toast('已复制到这台设备'), () => { }); } }, true);

/* 摆放：完整显示为 1 倍，可以放大后平移 */
let Z = { s: 1, x: 0, y: 0 }, k = 1;
function place() {
  if (!info.w) return; const W = innerWidth, H = innerHeight, d = devicePixelRatio || 1; let f = Math.min(W / info.w, H / info.h); if (f > 1 / d && f < 1.12 / d) f = 1 / d; k = f * Z.s; const w = info.w * k, h = info.h * k;
  Z.x = w <= W ? (W - w) / 2 : Math.min(0, Math.max(W - w, Z.x)); Z.y = h <= H ? (H - h) / 2 : Math.min(0, Math.max(H - h, Z.y)); $('cv').style.transform = `translate(${Z.x}px,${Z.y}px) scale(${k})`; pointer();
}
function pointer() {
  const r = $('rc'), c = $('cv'); if (!shape) return; const src = 'data:image/png;base64,' + shape.png;
  if (!touch && !R.view) { r.hidden = true; c.style.cursor = shape.w <= 128 && shape.h <= 128 ? `url(${src}) ${shape.hx} ${shape.hy}, default` : 'default'; return; }
  const p = vc || rpos, z = Math.max(k, .6); r.hidden = rpos.v === false && !vc; if (r.src !== src) r.src = src; r.style.transform = `translate(${Z.x + p.x * k - shape.hx * z}px,${Z.y + p.y * k - shape.hy * z}px) scale(${z})`;
}
addEventListener('resize', place); document.addEventListener('visibilitychange', () => { send({ t: 'vis', on: !document.hidden }); });
const can = () => S && info.w && !R.view, at = (x, y) => ({ x: Math.max(0, Math.min(info.w - 1, Math.round((x - Z.x) / k))), y: Math.max(0, Math.min(info.h - 1, Math.round((y - Z.y) / k))) });

/* 鼠标。移动每一帧最多发一次 */
const cv = $('cv'); let mv = null, wx = 0, wy = 0, raf = 0;
const flush = () => { raf = 0; if (mv) send({ t: 'mm', ...mv }); mv = null; if (Math.abs(wx) >= 1 || Math.abs(wy) >= 1) { send({ t: 'wheel', x: Math.round(wx), y: Math.round(wy) }); wx = wy = 0; } }, soon = () => raf ||= requestAnimationFrame(flush);
cv.addEventListener('pointermove', e => { if (e.pointerType === 'touch' || !can()) return; mv = at(e.clientX, e.clientY); soon(); });
cv.addEventListener('pointerdown', e => { if (e.pointerType === 'touch') return; $('panel').hidden = true; if (!can()) return; e.preventDefault(); $('ime').focus({ preventScroll: true }); cv.setPointerCapture(e.pointerId); flush(); send({ t: 'mb', b: e.button, d: true, ...at(e.clientX, e.clientY) }); });
cv.addEventListener('pointerup', e => { if (e.pointerType === 'touch' || !can()) return; flush(); send({ t: 'mb', b: e.button, d: false, ...at(e.clientX, e.clientY) }); });
cv.addEventListener('contextmenu', e => e.preventDefault()); cv.addEventListener('auxclick', e => e.preventDefault());
cv.addEventListener('wheel', e => { e.preventDefault(); if (!can()) return; const u = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? 400 : 1.2; wx += e.deltaX * u; wy -= e.deltaY * u; soon(); }, { passive: false });

/* 键盘。Mac 上的 ⌘ 当 Ctrl 用；粘贴前先把这台设备的剪贴板送过去 */
const code = c => mac && R.os !== 'darwin' ? c.replace('Meta', 'Control') : c, ime = $('ime');
addEventListener('keydown', e => {
  if (!can() || $('view').hidden || e.isComposing || !e.code || e.code === 'Unidentified' || !$('state').hidden) return; if (touch && e.key.length === 1 && !e.ctrlKey && !e.metaKey) return;
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.code === 'KeyV') return; /* 等 paste 事件 */
  e.preventDefault(); send({ t: 'key', c: code(e.code), d: true });
}, true);
addEventListener('keyup', e => { if (!can() || !e.code || (touch && e.key.length === 1)) return; send({ t: 'key', c: code(e.code), d: false }); }, true);
addEventListener('paste', e => { if (!can() || $('view').hidden) return; e.preventDefault(); const s = e.clipboardData.getData('text/plain'); if (s && s !== last) { last = s; send({ t: 'clip', s }); } setTimeout(() => { send({ t: 'key', c: 'KeyV', d: true }); send({ t: 'key', c: 'KeyV', d: false }); }, s ? 120 : 0); });
addEventListener('blur', () => can() && send({ t: 'up' }));
const typed = () => { const s = ime.value; ime.value = ''; if (s && can()) send({ t: 'text', s }); }; ime.addEventListener('input', e => { if (!e.isComposing) typed(); }); ime.addEventListener('compositionend', typed);
$('kbd').onclick = () => document.activeElement === ime ? ime.blur() : ime.focus();

/* 触屏：手指当触控板用。滑动移动光标，点一下是单击，两指点是右键，两指滑是滚动，捏合是缩放，点一下马上按住拖是拖动 */
let vc = null; const T = new Map(); let g = null, tapAt = 0;
const tap = (b, d) => send({ t: 'mb', b, d, x: Math.round(vc.x), y: Math.round(vc.y) }), two = () => { const [a, b] = [...T.values()]; return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) }; };
$('stage').addEventListener('pointerdown', e => {
  if (e.pointerType !== 'touch') return; e.preventDefault(); $('panel').hidden = true; if (!info.w) return; vc ||= { x: rpos.x || info.w / 2, y: rpos.y || info.h / 2 }; T.set(e.pointerId, { x: e.clientX, y: e.clientY });
  if (T.size === 1) { g = { t: Date.now(), m: 0, n: 1, drag: Date.now() - tapAt < 280 }; if (g.drag && can()) tap(0, true); } else if (T.size === 2 && g && !g.drag) { g.n = 2; g.p = two(); g.z = Z.s; }
});
$('stage').addEventListener('pointermove', e => {
  const p = T.get(e.pointerId); if (!p || !g) return; const dx = e.clientX - p.x, dy = e.clientY - p.y; p.x = e.clientX; p.y = e.clientY; g.m += Math.hypot(dx, dy); if (g.m < 6) return;
  if (T.size === 1 && g.n === 1) {
    const f = (1 + Math.min(1.8, Math.hypot(dx, dy) / 12)) / Math.max(k, .22); vc = { x: Math.max(0, Math.min(info.w - 1, vc.x + dx * f)), y: Math.max(0, Math.min(info.h - 1, vc.y + dy * f)) }; if (can()) { mv = { x: Math.round(vc.x), y: Math.round(vc.y) }; soon(); }
    const X = Z.x + vc.x * k, Y = Z.y + vc.y * k, e1 = 60; if (X < e1) Z.x += e1 - X; if (X > innerWidth - e1) Z.x -= X - innerWidth + e1; if (Y < e1) Z.y += e1 - Y; if (Y > innerHeight - e1) Z.y -= Y - innerHeight + e1; place();
  } else if (T.size === 2 && g.p) {
    const c = two(), q = g.q || g.p; if (!g.act) { const dd = Math.abs(c.d - g.p.d), mm = Math.hypot(c.x - g.p.x, c.y - g.p.y); if (dd < 16 && mm < 12) return; g.act = dd > mm * .8 ? 'zoom' : 'scroll'; }
    if (g.act === 'zoom') { const a = { x: (q.x - Z.x) / k, y: (q.y - Z.y) / k }, f = k / Z.s; Z.s = Math.max(1, Math.min(6, g.z * c.d / g.p.d)); Z.x = c.x - a.x * f * Z.s; Z.y = c.y - a.y * f * Z.s; place(); } else if (can()) { wx -= (c.x - q.x) * 2; wy += (c.y - q.y) * 2; soon(); } g.q = c;
  }
});
const lift = e => {
  if (!T.delete(e.pointerId) || !g || T.size) return; const s = g; g = null; if (!can()) return; flush();
  if (s.drag) { tap(0, false); tapAt = 0; return; } if (s.act || s.m > 14 || Date.now() - s.t > 500 || e.type === 'pointercancel') return; const b = s.n === 2 ? 2 : 0; tap(b, true); tap(b, false); tapAt = b ? 0 : Date.now();
};
$('stage').addEventListener('pointerup', lift); $('stage').addEventListener('pointercancel', lift);

/* ---- 启动 ---- */
$('kbd').hidden = !touch; $('fs').hidden = !document.documentElement.requestFullscreen;
scr = new Screen(cv); scr.onframe = s => send({ t: 'ack', s }); scr.onslow = () => { bad.push('av1-420'); hello(); }; scr.onerror = e => { console.warn(e); if (info.name && info.name !== 'jpeg' && (scr.fails = (scr.fails || 0) + 1) >= 2) { bad.push(info.name); scr.fails = 0; } hello(); };
$('add').onsubmit = e => { e.preventDefault(); const v = $('link').value.trim(); $('link').value = ''; pair(v); };
const fromHash = () => { if (location.hash.startsWith('#p=')) { const l = location.href; history.replaceState(null, '', location.pathname); pair(l); } }; /* 口令用过就从地址栏去掉 */
(async () => {
  try { if (!window.isSecureContext) throw new Error('请用 https:// 打开'); me = await get('me'); if (!me) { me = await newKey(); await put('me', me); } pcs = await get('pcs') || []; } catch (e) { return state('这个浏览器用不了', /X25519|Algorithm|Unrecognized/i.test(e.message + e.name) || e.name === 'NotSupportedError' ? '它不支持需要的加密方式，请更新到最新版。' : e.message, []); }
  list(); fromHash(); addEventListener('hashchange', fromHash);
})();
window.hop = { get s() { return S; }, get info() { return info; }, get pcs() { return pcs; }, get helpers() { return helpers; } }; /* 调试和测试用，拿不到私钥 */

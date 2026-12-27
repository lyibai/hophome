// 一次会话，和 internal/link 对应。操作端负责选线：每条线路一直测往返时间，挑最快的；断了就从另一条补发
import { CONNECT, PAIR, DATA, CTL, handshake, cat } from './e2e.js';
const enc = new TextEncoder(), dec = new TextDecoder(), CHUNK = 16384, FIN = 1, INNER = 2, EDGE = { direct: 0, own: 5, relay: 10, hop: 15 };

export class Session extends EventTarget {
  constructor(crypt) { super(); this.c = crypt; this.paths = new Map(); this.cur = null; this.keep = new Map(); this.base = this.next = this.want = this.acked = 0; this.ahead = new Map(); this.acc = []; this.ctls = new Set(); this.bad = new Set(); this.top = 0; this.moved = Date.now(); this.t = setInterval(() => this.tick(), 2000); }
  emit(t, d) { this.dispatchEvent(new CustomEvent(t, { detail: d })); }
  close(why = '') { if (this.dead) return; this.dead = true; clearInterval(this.t); for (const p of this.paths.values()) p.close(); this.paths.clear(); this.emit('close', why); }

  add(id, kind, write, close) {
    const p = { id, kind, write, close, rtt: 0, seen: Date.now(), out: Promise.resolve() };
    if (this.dead) { close(); return { recv() { }, gone() { } }; }
    const old = this.paths.get(id); this.paths.set(id, p); if (old) old.close(); if (!this.cur) this.cur = p; this.ping(p);
    return { recv: b => this.recv(p, b), gone: () => this.drop(p) };
  }
  drop(p) {
    if (this.paths.get(p.id) !== p) return; this.paths.delete(p.id); try { p.close(); } catch { }
    if (this.cur === p) { this.cur = null; this.use(this.best()); }
    if (!this.cur) return this.close('lost'); this.resend(); this.emit('paths');
  }
  resend() { for (const f of this.keep.values()) this.put(this.cur, f); this.moved = Date.now(); }
  /* 加密是异步的，按调用顺序排队发出 */
  put(p, frame) { p.out = p.out.then(async () => { const b = await frame; if (this.paths.get(p.id) === p) try { p.write(b); } catch { this.drop(p); } }); }
  ctl(p, b) { if (!this.dead) this.put(p, this.c.seal(CTL, b).frame); }
  ping(p) { const b = new Uint8Array(10); b[0] = 1; b[1] = p.id; new DataView(b.buffer).setFloat64(2, performance.now()); this.ctl(p, b); }
  score(p) { return p.rtt ? p.rtt + EDGE[p.kind] : 6e4; }
  best() { let b = null; for (const p of this.paths.values()) if (p.proved && (!b || this.score(p) < this.score(b))) b = p; return b; }
  use(p) { if (!p || p === this.cur) return; this.cur = p; this.ctl(p, Uint8Array.of(4, p.id)); this.emit('paths'); }
  tick() {
    for (const p of [...this.paths.values()]) { if (Date.now() - p.seen > 8000) this.drop(p); else this.ping(p); } if (this.dead) return;
    const b = this.best(); if (b && this.cur && this.score(b) < this.score(this.cur) * .85) this.use(b);
    if (this.keep.size && Date.now() - this.moved > 4000) this.resend(); if (this.want !== this.acked) this.ack(); this.emit('paths');
  }
  ack() { this.acked = this.want; const b = new Uint8Array(9); b[0] = 3; new DataView(b.buffer).setBigUint64(1, BigInt(this.want)); this.ctl(this.cur, b); }

  write(flag, b) {
    if (this.dead || !this.cur) return; if (!this.keep.size) this.moved = Date.now();
    for (let o = 0; ; o += CHUNK) { const last = o + CHUNK >= b.length, s = this.c.seal(DATA, cat(Uint8Array.of(flag | (last ? FIN : 0)), b.subarray(o, o + CHUNK))); this.keep.set(s.seq, s.frame); this.next = s.seq + 1; this.put(this.cur, s.frame); if (last) return; }
  }
  send(b) { this.write(0, b); }
  signal(m) { this.write(INNER, enc.encode(JSON.stringify(m))); }

  async recv(p, b) {
    let f; try { f = await this.c.open(b); } catch { /* 有人动过手脚：扔掉这条线路，也不再用那台中继；它是唯一的一条时，会话随之断开 */ if (this.paths.get(p.id) !== p) return; if (this.paths.size === 1) return this.close('tampered'); if (p.url) this.bad.add(p.url); return this.drop(p); } if (this.dead) return;
    p.seen = Date.now(); p.proved = true;
    if (f.kind === CTL) { if (f.seq + 2048 < this.top || this.ctls.has(f.seq)) return; this.ctls.add(f.seq); if (f.seq >= this.top) this.top = f.seq + 1; if (this.ctls.size > 4096) for (const x of this.ctls) if (x + 2048 < this.top) this.ctls.delete(x); return this.onctl(p, f.p); }
    if (f.seq < this.want || this.ahead.has(f.seq) || !f.p.length) return; if (f.seq > this.want + 4096) return this.close('gap'); this.ahead.set(f.seq, f.p);
    for (let d; (d = this.ahead.get(this.want)) && !this.dead;) {
      this.ahead.delete(this.want++); this.acc.push(d.subarray(1)); if (!(d[0] & FIN)) continue;
      const m = this.acc.length === 1 ? this.acc[0] : cat(...this.acc); this.acc = [];
      if (d[0] & INNER) { try { this.emit('signal', JSON.parse(dec.decode(m))); } catch (e) { console.warn(e); } } else this.onmessage?.(m);
    }
    if (this.want - this.acked >= 32 && this.cur) this.ack();
  }
  onctl(p, b) {
    const v = new DataView(b.buffer, b.byteOffset, b.length);
    if (b.length === 10 && b[0] === 1 && b[1] === p.id) { const r = b.slice(); r[0] = 2; this.ctl(p, r); }
    else if (b.length === 10 && b[0] === 2 && b[1] === p.id) { const d = Math.max(.1, performance.now() - v.getFloat64(2)); p.rtt = p.rtt && d > p.rtt / 2 ? (p.rtt * 3 + d) / 4 : d; /* 第一个来回可能压在还没接通的线路上，不能让它拖累后面的 */ }
    else if (b.length === 9 && b[0] === 3) { const n = Number(v.getBigUint64(1)); if (n > this.next) return; if (n > this.base) this.moved = Date.now(); for (; this.base < n; this.base++) this.keep.delete(this.base); }
  }
}

/* ---- 经中继连上一台电脑 ---- */
const WHY = { 4403: '这台中继只给它的主人用', 4404: '电脑不在线', 4408: '电脑没有响应', 4429: '中继太忙' };
/* 同时试几台中继，用最先握手成功的。只有它会真正开始会话，其余的关掉；配对口令因此也只用一次 */
export async function dial(relays, box, mode, me, peer, psk, name) {
  const errs = []; let won = null, busy = 0, i = 0, wake = () => { };
  const go = r => { busy++; one(r, box, mode, me, peer, psk, name).then(x => { if (won) x.drop(); else won = x; }, e => errs.push(e)).finally(() => { busy--; wake(); }); };
  while (!won && (i < relays.length || busy)) { /* 一台说不行就再问别的：中继可能是坏人开的，它的话不能算数 */
    if (i < relays.length && busy < 4) go(relays[i++]);
    let t; await new Promise(ok => { wake = ok; t = setTimeout(ok, i < relays.length ? 700 : 5000); }); clearTimeout(t);
  }
  if (won) return won.start(); const e = errs.find(e => e.final) || errs.find(e => e.code > 1 && e.code !== 4404) || errs.find(e => e.code === 1) || errs.find(e => e.code) || errs[0] || new Error('没有可用的中继'); throw e;
}
const secure = relay => {   const u = new URL(relay); if (u.protocol !== 'https:' && !['localhost', '127.0.0.1'].includes(u.hostname)) throw new Error('中继地址不安全'); return u.href.replace(/\/$/, ''); };
/* via 是离自己近的另一台中继，由它再连 relay */
async function connect(relay, box, via) {
  relay = secure(relay);
  const ws = new WebSocket((via ? secure(via) : relay).replace(/^http/, 'ws') + '/v1/to/' + encodeURIComponent(box) + (via ? '?via=' + encodeURIComponent(relay) : '')); ws.binaryType = 'arraybuffer';
  await new Promise((ok, no) => { const t = setTimeout(() => { ws.close(); no(new Error('连不上中继')); }, 10000); ws.onopen = () => { clearTimeout(t); ok(); }; ws.onerror = () => { clearTimeout(t); no(new Error('连不上中继')); }; }); return ws;
}
const attachWS = (s, id, ws, url, via) => { const h = s.add(id, via ? 'hop' : 'relay', b => { if (ws.readyState !== 1) throw new Error('closed'); ws.send(b); }, () => ws.close()), p = s.paths.get(id); if (p) { p.url = via || url; p.to = via && url; } ws.onmessage = e => h.recv(new Uint8Array(e.data)); ws.onclose = () => h.gone(); return h; };
async function one(relay, box, mode, me, peer, psk, name) {
  const ws = await connect(relay, box), q = []; let wake = null, end = null; ws.onmessage = e => { q.push(new Uint8Array(e.data)); wake?.(); }; ws.onclose = e => { end = e; wake?.(); };
  try {
    const { crypt, reply } = await handshake(mode, me, peer, psk, enc.encode(JSON.stringify({ name })), async m => {
      ws.send(m); const until = Date.now() + 15000;
      while (!q.length) { if (end || Date.now() > until) { const e = new Error(WHY[end?.code] || (mode === PAIR ? '二维码已失效，请在电脑上重新生成' : '对方没有接受，可能已经移除了这台设备')); e.code = end?.code || 1; e.final = end?.code === 4000; throw e; } await new Promise(r => { wake = r; setTimeout(r, 500); }); }
      return q.shift();
    });
    return { drop: () => ws.close(), start() { const s = new Session(crypt), h = attachWS(s, 0, ws, relay); while (q.length) h.recv(q.shift()); if (end) h.gone(); let info = {}; try { info = JSON.parse(dec.decode(reply)); } catch { } return { s, info }; } };
  } catch (e) { ws.close(); if (e instanceof DOMException) { const x = new Error('身份核对失败：对方不是你配对的那台电脑'); x.final = true; throw x; } throw e; }
}
/* 从另一台中继再接一条线路进来。票在加密会话里交给电脑，只能用一次 */
export async function more(s, relay, box, via) {
  const id = nextId(), t = crypto.getRandomValues(new Uint8Array(32)), ok = signalOf(s, m => m.t === 'join' && m.id === id); s.signal({ t: 'join', id, ticket: btoa(String.fromCharCode(...t)) }); await ok;
  const ws = await connect(relay, box, via); if (s.dead) return ws.close(); ws.send(cat(Uint8Array.of(0x12), t)); attachWS(s, id, ws, relay, via); return s.paths.get(id);
}
/* 两台中继接力：每边都走离自己近的一台，中间一段是服务器之间的线路。逐条实测，比现在快才留下 */
export async function hop(s, near, far, box) {
  for (const n of near) for (const f of far) {
    if (s.dead || s.cur?.kind !== 'relay') return; if (n.url === secure(f) || s.bad.has(n.url) || n.rtt > s.cur.rtt * .7) continue;
    let p; try { p = await more(s, f, box, n.url); } catch { continue; } if (!p) continue; await new Promise(r => setTimeout(r, 5000));
    if (s.paths.get(p.id) === p && s.cur !== p) s.drop(p);
  }
}

/* ---- 直连，以及经自己另一台电脑 ---- */
let ids = 0;
const nextId = () => ids = ids % 250 + 1;
const signalOf = (s, want, ms = 15000) => new Promise((ok, no) => {
  const f = e => { if (want(e.detail)) { off(); ok(e.detail); } }, x = () => { off(); no(new Error('closed')); }, t = setTimeout(x, ms);
  const off = () => { clearTimeout(t); s.removeEventListener('signal', f); s.removeEventListener('close', x); }; s.addEventListener('signal', f); s.addEventListener('close', x);
});
async function offer(stun) {
  const pc = new RTCPeerConnection({ iceServers: stun?.length ? [{ urls: stun }] : [] }), dc = pc.createDataChannel('hop'); dc.binaryType = 'arraybuffer';
  await pc.setLocalDescription(await pc.createOffer());
  await new Promise(r => { if (pc.iceGatheringState === 'complete') return r(); pc.onicegatheringstatechange = () => pc.iceGatheringState === 'complete' && r(); setTimeout(r, 2500); });
  return { pc, dc, sdp: pc.localDescription.sdp };
}
function attach(s, id, kind, { pc, dc }) {
  let h; const t = setTimeout(() => h || pc.close(), 25000);
  const up = () => { if (h) return; clearTimeout(t); h = s.add(id, kind, b => { if (dc.readyState !== 'open') throw new Error('closed'); dc.send(b); }, () => pc.close()); dc.onmessage = e => h.recv(new Uint8Array(e.data)); dc.onclose = () => h.gone(); };
  if (dc.readyState === 'open') up(); else dc.onopen = up; pc.onconnectionstatechange = () => { if (['failed', 'closed'].includes(pc.connectionState)) h?.gone(); }; s.addEventListener('close', () => pc.close());
}
export async function direct(s, stun) {
  const id = nextId(), o = await offer(stun), got = signalOf(s, m => m.t === 'answer' && m.id === id);
  s.signal({ t: 'offer', id, kind: 'direct', sdp: o.sdp });
  try { const a = await got; attach(s, id, 'direct', o); await o.pc.setRemoteDescription({ type: 'answer', sdp: a.sdp }); } catch (e) { o.pc.close(); throw e; }
}
/* via 是和自己另一台电脑的会话。它只搬 s 的密文，没有 s 的密钥 */
export async function own(s, via, stun) {
  const id = nextId(), o = await offer(stun), b = signalOf(via, m => ['bridge', 'nobridge'].includes(m.t) && m.id === id);
  via.signal({ t: 'bridge', id, sdp: o.sdp });
  try {
    const r = await b; if (r.t !== 'bridge') throw new Error('nobridge');
    const got = signalOf(s, m => m.t === 'answer' && m.id === id); s.signal({ t: 'offer', id, kind: 'own', sdp: r.offer });
    attach(s, id, 'own', o); await o.pc.setRemoteDescription({ type: 'answer', sdp: r.answer }); via.signal({ t: 'bridge2', id, sdp: (await got).sdp });
  } catch (e) { o.pc.close(); throw e; }
}
export { CONNECT, PAIR, signalOf };

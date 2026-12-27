// 端到端加密，和 internal/e2e 对应。Noise 协议 IK / IKpsk2，X25519 + AES-256-GCM + SHA-256，全部用浏览器自带的 WebCrypto
const S = crypto.subtle, enc = new TextEncoder(), NONE = new Uint8Array();
export const cat = (...a) => { const r = new Uint8Array(a.reduce((n, x) => n + x.length, 0)); let o = 0; for (const x of a) { r.set(x, o); o += x.length; } return r; };
export const b64 = b => btoa(String.fromCharCode(...b)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
export const unb64 = s => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0));
const sha = async (...a) => new Uint8Array(await S.digest('SHA-256', cat(...a)));
const hmac = async (k, ...a) => new Uint8Array(await S.sign('HMAC', await S.importKey('raw', k, { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']), cat(...a)));
const nonce = n => { const b = new Uint8Array(12); new DataView(b.buffer).setBigUint64(4, BigInt(n)); return b; };
const aes = k => S.importKey('raw', k, 'AES-GCM', false, ['encrypt', 'decrypt']);
const dh = async (priv, pub) => new Uint8Array(await S.deriveBits({ name: 'X25519', public: await S.importKey('raw', pub, { name: 'X25519' }, false, []) }, priv, 256));

export const CONNECT = 1, PAIR = 2, DATA = 1, CTL = 2;

/* 长期密钥：私钥不可导出，只存在这个浏览器里 */
export async function newKey(extractable = false) {
  const k = await S.generateKey({ name: 'X25519' }, extractable, ['deriveBits']);
  return { priv: k.privateKey, pub: new Uint8Array(await S.exportKey('raw', k.publicKey)) };
}

class Sym { // Noise 规范里的 SymmetricState
  async init(name, prologue) { const b = enc.encode(name); this.h = b.length > 32 ? await sha(b) : cat(b, new Uint8Array(32 - b.length)); this.ck = this.h; this.k = null; this.n = 0; await this.mixHash(prologue); }
  async mixHash(d) { this.h = await sha(this.h, d); }
  async hkdf(ikm, n) { const t = await hmac(this.ck, ikm), o = [await hmac(t, Uint8Array.of(1))]; for (let i = 2; i <= n; i++) o.push(await hmac(t, o[i - 2], Uint8Array.of(i))); return o; }
  async mixKey(d) { const [ck, k] = await this.hkdf(d, 2); this.ck = ck; this.k = await aes(k); this.n = 0; }
  async mixKeyHash(d) { const [ck, h, k] = await this.hkdf(d, 3); this.ck = ck; await this.mixHash(h); this.k = await aes(k); this.n = 0; }
  async seal(p) { const c = this.k ? new Uint8Array(await S.encrypt({ name: 'AES-GCM', iv: nonce(this.n++), additionalData: this.h }, this.k, p)) : p; await this.mixHash(c); return c; }
  async open(c) { const p = this.k ? new Uint8Array(await S.decrypt({ name: 'AES-GCM', iv: nonce(this.n++), additionalData: this.h }, this.k, c)) : c; await this.mixHash(c); return p; }
}

/* 发起方。exchange 把第一条发出去并等回复 */
export async function handshake(mode, me, peer, psk, payload, exchange) {
  const s = new Sym(), pair = mode === PAIR;
  await s.init(`Noise_IK${pair ? 'psk2' : ''}_25519_AESGCM_SHA256`, cat(enc.encode('hophome/1|'), Uint8Array.of(mode)));
  await s.mixHash(peer);
  const e = await newKey();
  await s.mixHash(e.pub); if (pair) await s.mixKey(e.pub);
  await s.mixKey(await dh(e.priv, peer));
  const st = await s.seal(me.pub);
  await s.mixKey(await dh(me.priv, peer));
  const r = await exchange(cat(Uint8Array.of(0x10, mode), e.pub, st, await s.seal(payload)));
  if (r.length < 1 + 32 + 16 || r[0] !== 0x11) throw new Error('denied');
  const re = r.slice(1, 33);
  await s.mixHash(re); if (pair) await s.mixKey(re);
  await s.mixKey(await dh(e.priv, re));
  await s.mixKey(await dh(me.priv, re));
  if (pair) await s.mixKeyHash(psk);
  const reply = await s.open(r.slice(33)), [k1, k2] = await s.hkdf(NONE, 2);
  return { crypt: await Crypt.from(k1, k2), reply };
}

const expand = (k, info) => hmac(k, enc.encode(info), Uint8Array.of(1));
const HEAD = 9, MAXSEQ = 2 ** 40;
export class Crypt {
  static async from(out, inn) { const c = new Crypt(); c.o = []; c.i = []; c.n = [0, 0]; for (const n of ['hophome data', 'hophome ctl']) { c.o.push(await aes(await expand(out, n))); c.i.push(await aes(await expand(inn, n))); } return c; }
  /* 序号在调用时就定下来，所以并发加密也不会用错 */
  seal(kind, p) { const n = this.n[kind - 1]++; if (n >= MAXSEQ) throw new Error('too long'); const h = new Uint8Array(HEAD); h[0] = kind; new DataView(h.buffer).setBigUint64(1, BigInt(n)); return { seq: n, frame: S.encrypt({ name: 'AES-GCM', iv: nonce(n), additionalData: h }, this.o[kind - 1], p).then(c => cat(h, new Uint8Array(c))) }; }
  async open(b) {
    if (b.length < HEAD + 16 || (b[0] !== DATA && b[0] !== CTL)) throw new Error('bad frame');
    const seq = Number(new DataView(b.buffer, b.byteOffset).getBigUint64(1)); if (seq >= MAXSEQ) throw new Error('bad frame');
    return { kind: b[0], seq, p: new Uint8Array(await S.decrypt({ name: 'AES-GCM', iv: nonce(seq), additionalData: b.subarray(0, HEAD) }, this.i[b[0] - 1], b.subarray(HEAD))) };
  }
}

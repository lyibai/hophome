// 画二维码：只用字节模式和最低一级纠错，和电脑上显示的配对码一样
const EC = [7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30];
const NB = [1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25];
const raw = v => { let r = (16 * v + 128) * v + 64; if (v > 1) { const n = Math.floor(v / 7) + 2; r -= (25 * n - 10) * n - 55; if (v > 6) r -= 36; } return r; };
const mul = (x, y) => { let z = 0; for (let i = 7; i >= 0; i--) { z = (z << 1) ^ ((z >>> 7) * 0x11d); z ^= ((y >>> i) & 1) * x; } return z; };
const divisor = n => { const r = Array(n).fill(0); r[n - 1] = 1; let root = 1; for (let i = 0; i < n; i++) { for (let j = 0; j < n; j++) { r[j] = mul(r[j], root); if (j + 1 < n) r[j] ^= r[j + 1]; } root = mul(root, 2); } return r; };
const remainder = (d, g) => { const r = Array(g.length).fill(0); for (const b of d) { const f = b ^ r.shift(); r.push(0); g.forEach((c, i) => r[i] ^= mul(c, f)); } return r; };

/* 返回一个方阵，true 是黑。太长时返回 null */
export function qr(text) {
  const b = new TextEncoder().encode(text); let v = 1; const room = v => (raw(v) >> 3) - EC[v - 1] * NB[v - 1]; while (v <= 40 && 4 + (v < 10 ? 8 : 16) + b.length * 8 > room(v) * 8) v++; if (v > 40) return null;
  const bits = [], push = (x, n) => { for (let i = n - 1; i >= 0; i--) bits.push((x >>> i) & 1); }, cap = room(v) * 8; push(4, 4); push(b.length, v < 10 ? 8 : 16); for (const x of b) push(x, 8);
  push(0, Math.min(4, cap - bits.length)); push(0, (8 - bits.length % 8) % 8); for (let p = 0xec; bits.length < cap; p ^= 0xec ^ 0x11) push(p, 8);
  const data = []; for (let i = 0; i < bits.length; i += 8) data.push(parseInt(bits.slice(i, i + 8).join(''), 2));
  const nb = NB[v - 1], ec = EC[v - 1], total = raw(v) >> 3, short = nb - total % nb, len = Math.floor(total / nb), g = divisor(ec), blocks = []; for (let i = 0, k = 0; i < nb; i++) { const d = data.slice(k, k += len - ec + (i < short ? 0 : 1)), e = remainder(d, g); if (i < short) d.push(null); blocks.push([...d, ...e]); }
  const code = []; for (let i = 0; i <= len; i++) for (const x of blocks) if (x[i] !== null && x[i] !== undefined) code.push(x[i]);

  const n = v * 4 + 17, m = Array.from({ length: n }, () => Array(n).fill(false)), fix = Array.from({ length: n }, () => Array(n).fill(false)), set = (x, y, d) => { m[y][x] = d; fix[y][x] = true; };
  for (let i = 0; i < n; i++) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0); }
  for (const [cx, cy] of [[3, 3], [n - 4, 3], [3, n - 4]]) for (let y = -4; y <= 4; y++) for (let x = -4; x <= 4; x++) { const d = Math.max(Math.abs(x), Math.abs(y)); if (cx + x >= 0 && cx + x < n && cy + y >= 0 && cy + y < n) set(cx + x, cy + y, d !== 2 && d !== 4); }
  if (v > 1) { const k = Math.floor(v / 7) + 2, step = Math.floor((v * 8 + k * 3 + 5) / (k * 4 - 4)) * 2, at = [6]; for (let p = n - 7; at.length < k; p -= step) at.splice(1, 0, p); at.forEach((x, i) => at.forEach((y, j) => { if ((i === 0 && j === 0) || (i === 0 && j === k - 1) || (i === k - 1 && j === 0)) return; for (let dy = -2; dy <= 2; dy++) for (let dx = -2; dx <= 2; dx++) set(x + dx, y + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1); })); }
  if (v > 6) { let r = v; for (let i = 0; i < 12; i++) r = (r << 1) ^ ((r >>> 11) * 0x1f25); const w = (v << 12) | r; for (let i = 0; i < 18; i++) { const d = !!((w >>> i) & 1), a = n - 11 + i % 3, c = Math.floor(i / 3); set(a, c, d); set(c, a, d); } }
  const format = k => { const d = (1 << 3) | k; let r = d; for (let i = 0; i < 10; i++) r = (r << 1) ^ ((r >>> 9) * 0x537); const w = ((d << 10) | r) ^ 0x5412, bit = i => !!((w >>> i) & 1); for (let i = 0; i <= 5; i++) set(8, i, bit(i)); set(8, 7, bit(6)); set(8, 8, bit(7)); set(7, 8, bit(8)); for (let i = 9; i < 15; i++) set(14 - i, 8, bit(i)); for (let i = 0; i < 8; i++) set(n - 1 - i, 8, bit(i)); for (let i = 8; i < 15; i++) set(8, n - 15 + i, bit(i)); set(8, n - 8, true); };
  format(0); let i = 0; for (let r = n - 1; r >= 1; r -= 2) { if (r === 6) r = 5; for (let q = 0; q < n; q++) for (let j = 0; j < 2; j++) { const x = r - j, y = ((r + 1) & 2) === 0 ? n - 1 - q : q; if (!fix[y][x] && i < code.length * 8) { m[y][x] = !!((code[i >>> 3] >>> (7 - (i & 7))) & 1); i++; } } }
  const masks = [(x, y) => (x + y) % 2, (x, y) => y % 2, x => x % 3, (x, y) => (x + y) % 3, (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2, (x, y) => x * y % 2 + x * y % 3, (x, y) => (x * y % 2 + x * y % 3) % 2, (x, y) => ((x + y) % 2 + x * y % 3) % 2];
  const flip = k => { for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) if (!fix[y][x] && masks[k](x, y) === 0) m[y][x] = !m[y][x]; };
  /* 挑一种花纹，避免大块同色和看起来像定位角的地方，扫起来才快 */
  const cost = () => { let c = 0, dark = 0; const line = a => { let run = 0, last = null; const s = a.map(d => d ? 1 : 0).join(''); for (const d of a) { if (d === last) { run++; if (run === 5) c += 3; else if (run > 5) c++; } else { last = d; run = 1; } } for (const p of ['10111010000', '00001011101']) for (let k = s.indexOf(p); k >= 0; k = s.indexOf(p, k + 1)) c += 40; }; for (let y = 0; y < n; y++) { line(m[y]); line(m.map(r => r[y])); for (let x = 0; x < n; x++) { dark += m[y][x]; if (x && y && m[y][x] === m[y - 1][x] && m[y][x] === m[y][x - 1] && m[y][x] === m[y - 1][x - 1]) c += 3; } } return c + Math.floor(Math.abs(dark * 20 - n * n * 10) / (n * n)) * 10; };
  let best = 0, low = Infinity; for (let k = 0; k < 8; k++) { flip(k); format(k); const c = cost(); if (c < low) { low = c; best = k; } flip(k); } flip(best); format(best); return m;
}

/* 白底黑码，四周留白，深色界面里也能扫 */
export function draw(text) {
  const m = qr(text); if (!m) return null; const n = m.length + 8, z = Math.max(2, Math.ceil(640 / n)), c = document.createElement('canvas'); c.width = c.height = n * z; const g = c.getContext('2d'); g.fillStyle = '#fff'; g.fillRect(0, 0, n * z, n * z); g.fillStyle = '#000'; m.forEach((r, y) => r.forEach((d, x) => d && g.fillRect((x + 4) * z, (y + 4) * z, z, z))); c.className = 'qr'; return c;
}

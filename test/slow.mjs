// 在模拟的慢网络里测远程桌面：多久看到画面、动画每秒几帧、按键到看见反应比网络本身多花多久。
// 改动传画面的代码前后各跑一次来对比，结果受这台机器快慢影响，不作为通过与否的标准。
// 需要 Linux、Xvfb、xterm、ffplay 和 Playwright。用法：node test/slow.mjs <hophome 程序> [只跑名字里有这个词的]
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, rmSync } from 'node:fs';
import { createServer, connect } from 'node:net';
import { tmpdir } from 'node:os';
const { chromium } = createRequire(import.meta.url)('playwright');
const bin = process.argv[2], only = process.argv[3] || '', dir = mkdtempSync(tmpdir() + '/slow-'), kids = [], sleep = ms => new Promise(r => setTimeout(r, ms));
const start = (cmd, args, env = {}) => { const p = spawn(cmd, args, { env: { ...process.env, ...env } }); p.log = ''; for (const s of [p.stdout, p.stderr]) s.on('data', b => p.log += b); kids.push(p); return p; };
const until = async (what, f, ms = 60000) => { for (const end = Date.now() + ms; Date.now() < end; await sleep(20)) { const v = await f(); if (v) return v; } throw new Error('等不到：' + what); };

// 一条慢线路：两头各经过一次，合起来来回 rtt 毫秒，每秒 kbps 千比特，路上最多排 queue 毫秒的队（再多就让发送的一方等）
let net = { rtt: 0, kbps: 1e6, queue: 200 };
const slow = to => createServer(a => {
  const b = connect(to, '127.0.0.1'); a.setNoDelay(); b.setNoDelay();
  for (const [x, y] of [[a, b], [b, a]]) {
    let free = 0; const q = []; let t = null;
    const out = () => { t = null; const now = performance.now(); while (q.length && q[0][0] <= now) y.write(q.shift()[1]); if (q.length) t = setTimeout(out, Math.max(1, q[0][0] - now)); };
    x.on('data', d => { const now = performance.now(); for (let o = 0; o < d.length; o += 1400) { const c = d.subarray(o, o + 1400); free = Math.max(free, now) + c.length * 8 / net.kbps; q.push([free + net.rtt / 4, c]); } t ??= setTimeout(out, 1); if (free - now > net.queue) { x.pause(); setTimeout(() => x.resume(), free - now - net.queue); } });
    x.on('error', () => { }); x.on('close', () => { y.destroy(); clearTimeout(t); });
  }
});
const CASES = [
  ['近处的好网络', { rtt: 20, kbps: 50000, queue: 100 }], ['跨国，带宽够用', { rtt: 250, kbps: 20000, queue: 100 }], ['跨国，带宽一般', { rtt: 250, kbps: 5000, queue: 300 }], ['绕了远路', { rtt: 400, kbps: 10000, queue: 200 }], ['很慢的网络', { rtt: 180, kbps: 1000, queue: 600 }],
];
const PORT = 18600, env = { DISPLAY: ':78', HOPHOME_DIR: dir + '/c', HOP_KEEP_DISPLAY: '1', HOME: dir + '/h', XDG_RUNTIME_DIR: dir + '/r', HOPHOME_LANG: 'zh' };
let browser;
try {
  mkdirSync(env.HOME); mkdirSync(env.XDG_RUNTIME_DIR, { mode: 0o700 }); start(bin, ['relay', '-listen', `127.0.0.1:${PORT}`, '-stun', '', '-certs', dir + '/k'], env); slow(PORT).listen(PORT + 1, '127.0.0.1');
  start('Xvfb', [':78', '-screen', '0', '1280x800x24', '-ac', '-noreset']); await sleep(1500);
  start('xterm', ['-T', 'keys', '-geometry', '100x55+0+0', '-e', 'stty -echo; while read -rsn1 k; do [ "$k" = a ] && printf "\\033[41m\\033[2J" || printf "\\033[44m\\033[2J"; done'], env); await sleep(500);
  execFileSync(bin, ['setup', '-relay', `http://localhost:${PORT + 1}`, '-stun', '', '-name', 'slow'], { env: { ...process.env, ...env } });
  const run = start(bin, ['run'], env), link = (await until('配对链接', () => run.log.match(/https?:\S+#p=\S+/)))[0];
  browser = await chromium.launch(); const ctx = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 800 } }); await ctx.addInitScript(() => { window.RTCPeerConnection = class { constructor() { throw new Error('只测中继'); } }; });
  const page = await ctx.newPage(); await page.goto(link); const go = page.getByRole('button', { name: '现在连接' }); await go.waitFor(); let first = true;
  const echo = async k => { // 从按键到画面里的颜色变过来
    return page.evaluate(k => new Promise(ok => { const g = document.getElementById('cv').getContext('2d'), t = performance.now(); dispatchEvent(new KeyboardEvent('keydown', { code: k === 'a' ? 'KeyA' : 'KeyB', key: k, bubbles: true })); dispatchEvent(new KeyboardEvent('keyup', { code: k === 'a' ? 'KeyA' : 'KeyB', key: k, bubbles: true })); const f = () => { const d = g.getImageData(300, 600, 1, 1).data, w = performance.now() - t; (k === 'a' ? d[0] > 120 && d[2] < 80 : d[2] > 120 && d[0] < 80) || w > 8000 ? ok(w) : setTimeout(f, 4); }; f(); }), k);
  };
  const echoes = async n => { const r = []; for (let i = 0; i < n; i++) { r.push(await echo(i % 2 ? 'b' : 'a')); await sleep(300 + i * 37 % 200); } r.sort((a, b) => a - b); return [r[n >> 1], r[n - 1]].map(v => Math.round(v - net.rtt)); };
  const focus = () => execFileSync('xdotool', ['search', '--name', '^keys$', 'windowfocus'], { env: { ...process.env, ...env } });
  for (const [name, n] of CASES) {
    if (!name.includes(only)) continue; net = n; await sleep(3000);
    if (first) await go.click(); else await page.locator('.pc').getByRole('button', { name: '连接' }).click(); first = false; const t = Date.now();
    await page.evaluate(() => { document.getElementById('cv').width = 1; }); await until('画面', () => page.evaluate(() => { const c = document.getElementById('cv'); return c.width === 1280 && c.getContext('2d').getImageData(300, 400, 1, 1).data[3] && scrSeen(); function scrSeen() { return document.getElementById('state').hidden && hop.info.w; } })); const open = Date.now() - t;
    await page.evaluate(() => { hop.count = 0; const s = hop.s, f = s.send.bind(s), D = new TextDecoder(); s.send = b => { if (D.decode(b.subarray(1, 11)) === '{"t":"ack"') hop.count++; f(b); }; const g = s.onmessage; hop.q = []; s.onmessage = b => { if (b[0] === 2) { const m = JSON.parse(D.decode(b.subarray(1))); if (m.t === 'stat') hop.q.push(m); } g(b); }; s.send(new TextEncoder().encode('\x02{"t":"stat","on":true}')); }); focus(); await sleep(1500);
    const still = await echoes(8);
    const v = start('ffplay', ['-loglevel', 'quiet', '-an', '-noborder', '-left', '640', '-top', '0', '-x', '640', '-y', '400', '-f', 'lavfi', 'testsrc2=s=640x400:r=30,noise=alls=10:allf=t'], { ...env, SDL_AUDIODRIVER: 'dummy' }); await sleep(1500); focus();
    const fps = []; for (let i = 0; i < 6; i++) { const a = await page.evaluate(() => hop.count); await sleep(2000); fps.push(Math.round((await page.evaluate(() => hop.count) - a) / 2)); }
    const q = await page.evaluate(() => hop.q.slice(-8)), mean = k => Math.round(q.reduce((a, m) => a + m[k], 0) / q.length), busy = await echoes(8); v.kill(); await sleep(500);
    console.log(`${name}（来回 ${n.rtt} 毫秒，${n.kbps / 1000} Mbps）：${open} 毫秒看到画面；每秒 ${fps.join(' ')} 帧，压缩 ${mean('q')}（越小越清晰），估计带宽 ${mean('bw')} kbps；按键比网络多花 ${still[0]} 毫秒（最慢 ${still[1]}），有动画时 ${busy[0]}（最慢 ${busy[1]}）`);
    await page.getByRole('button', { name: '断开' }).click();
  }
} catch (e) { console.log('✗', e.message, await browser?.contexts()[0]?.pages()[0]?.evaluate(() => [document.getElementById('state').innerText, document.getElementById('cv').width, JSON.stringify(hop.info).slice(0, 200)])); process.exitCode = 1; } finally { await browser?.close(); for (const k of kids) k.kill('SIGKILL'); rmSync(dir, { recursive: true, force: true }); }
process.exit(process.exitCode);

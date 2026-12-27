// 两台中继接力：电脑挂在远处的中继上，操作的人离它远、离另一台近。看浏览器会不会自己找到更快的走法。
// 需要 Linux、Xvfb 和 Playwright。用法：node test/hop.mjs <hophome 程序>
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs';
import { createServer, connect } from 'node:net';
import { createServer as web } from 'node:http';
import { tmpdir } from 'node:os';
import assert from 'node:assert/strict';
const { chromium } = createRequire(import.meta.url)('playwright');
const bin = process.argv[2], dir = mkdtempSync(tmpdir() + '/hop2-'), kids = [], sleep = ms => new Promise(r => setTimeout(r, ms));
const start = (cmd, args, env = {}) => { const p = spawn(cmd, args, { env: { ...process.env, ...env } }); p.log = ''; for (const s of [p.stdout, p.stderr]) s.on('data', b => p.log += b); kids.push(p); return p; };
const until = async (what, f, ms = 15000) => { for (const end = Date.now() + ms; Date.now() < end; await sleep(100)) { const v = await f(); if (v) return v; } throw new Error('等不到：' + what); };
const env = { DISPLAY: ':79', HOPHOME_DIR: dir + '/c', HOP_KEEP_DISPLAY: '1', HOME: dir + '/h', XDG_RUNTIME_DIR: dir + '/r', HOPHOME_LANG: 'zh' }, cli = (...a) => execFileSync(bin, a, { env: { ...process.env, ...env }, encoding: 'utf8' });
const FAR = 18620, NEAR = 18621, LIST = 18622, SLOW = 18630, REAL = 18631, at = p => `http://localhost:${p}`;
/* 只有浏览器去远处中继的那一段慢，来回多 200 毫秒；两台中继之间很快 */
const slow = createServer(a => { const b = connect(FAR, '127.0.0.1'); for (const [x, y] of [[a, b], [b, a]]) { x.setNoDelay(); x.on('data', d => setTimeout(() => y.writable && y.write(d), 100)); x.on('error', () => { }); x.on('close', () => setTimeout(() => y.destroy(), 100)); } }).listen(SLOW, '127.0.0.1');
/* 近处那台只有浏览器找得到，这样电脑不会也挂上去 */
let browser, code = 0;
try {
  mkdirSync(env.HOME); mkdirSync(env.XDG_RUNTIME_DIR, { mode: 0o700 });
  const pub = cli('list', 'keygen', '-out', dir + '/k').trim().split('：').pop(), src = at(LIST) + '/list.json#' + pub;
  writeFileSync(dir + '/e.json', JSON.stringify([{ url: at(FAR), owner: '远处' }, { url: at(NEAR), owner: '近处' }])); const list = cli('list', 'sign', '-key', dir + '/k', dir + '/e.json');
  const page_ = web((q, r) => { r.setHeader('Access-Control-Allow-Origin', '*'); r.end(list); }).listen(LIST, '127.0.0.1'); page_.unref(); await sleep(200);
  for (const [p, n] of [[FAR, 'far'], [REAL, 'near']]) start(bin, ['relay', '-listen', `127.0.0.1:${p}`, '-stun', '', '-certs', `${dir}/${n}`, '-share', 'yes', '-page', 'yes', '-list', src]);
  start('Xvfb', [':79', '-screen', '0', '1280x800x24', '-ac', '-noreset']); await sleep(1500);
  cli('setup', '-stun', '', '-name', '远处的电脑', '-list', src, '-page', at(FAR)); const run = start(bin, ['run'], env), link = (await until('配对链接', () => run.log.match(/https?:\S+#p=\S+/)))[0];
  browser = await chromium.launch({ args: [`--host-resolver-rules=MAP localhost:${FAR} 127.0.0.1:${SLOW}, MAP localhost:${NEAR} 127.0.0.1:${REAL}`] }); const ctx = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 800 } }); await ctx.addInitScript(() => { window.RTCPeerConnection = class { constructor() { throw new Error('这里只试中继'); } }; });
  const page = await ctx.newPage(); await page.goto(link); await page.getByRole('button', { name: '现在连接' }).click(); await page.waitForFunction(() => hop.info.w === 1280);
  const rtt = () => page.evaluate(() => [hop.s?.cur?.kind, Math.round(hop.s?.cur?.rtt)]); await until('测出时间', async () => (await rtt())[1] > 0); const a = await rtt(); assert.equal(a[0], 'relay'); assert(a[1] >= 200);
  await until('改走两台中继', async () => (await rtt())[0] === 'hop', 60000); const b = await rtt(); assert(b[1] < a[1] / 2, `${a} ${b}`); console.log(`✓ 自己换到两台中继接力，来回从 ${a[1]} 毫秒降到 ${b[1]} 毫秒（模拟的延迟）`);
  await page.mouse.move(640, 400); await until('鼠标', () => execFileSync('xdotool', ['getmouselocation'], { env: { ...process.env, ...env }, encoding: 'utf8' }).startsWith('x:640 y:400')); await page.getByRole('button', { name: /经两台中继/ }).click(); assert(await page.getByText(`localhost:${NEAR} → localhost:${FAR}`).isVisible()); console.log('✓ 接力时照常操作，线路面板里看得到两台');
  kids[1].kill(); await until('回到一台', async () => (await rtt())[0] === 'relay'); await page.mouse.move(300, 300); await until('鼠标', () => execFileSync('xdotool', ['getmouselocation'], { env: { ...process.env, ...env }, encoding: 'utf8' }).startsWith('x:300 y:300')); console.log('✓ 近处那台断了，马上回到原来的线路，会话不断');
} catch (e) { code = 1; console.error('✗', e); for (const k of kids) if (k.log) console.error('---', k.spawnargs.join(' ').slice(0, 100), '\n' + k.log.replace(/.*[█▀▄].*\n/g, '').slice(-800)); }
finally { await browser?.close(); slow.close(); for (const k of kids) k.kill('SIGKILL'); } process.exit(code);

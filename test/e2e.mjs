// 从头到尾走一遍：真的中继、两台「电脑」（各有一个虚拟屏幕）、真的浏览器。
// 需要 Linux、Xvfb、xterm、xclip、xdotool、pulseaudio 和 Playwright。用法：go build -o /tmp/hophome ./cmd/hophome && node test/e2e.mjs /tmp/hophome [截图目录]
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync, existsSync, mkdirSync } from 'node:fs';
import { randomBytes } from 'node:crypto';
import { tmpdir } from 'node:os';
import assert from 'node:assert/strict';
const { chromium, devices } = createRequire(import.meta.url)('playwright');
const bin = process.argv[2], shots = process.argv[3], dir = mkdtempSync(tmpdir() + '/hop-'), kids = [], sleep = ms => new Promise(r => setTimeout(r, ms));
const start = (cmd, args, env = {}) => { const p = spawn(cmd, args, { env: { ...process.env, ...env } }); p.log = ''; for (const s of [p.stdout, p.stderr]) s.on('data', b => p.log += b); kids.push(p); return p; };
const until = async (what, f, ms = 15000) => { for (const end = Date.now() + ms; Date.now() < end; await sleep(50)) { const v = await f(); if (v) return v; } throw new Error('等不到：' + what); };
process.env.HOPHOME_LANG = 'zh';
const ok = s => console.log('✓ ' + s), PORT = 18480, URL_ = `http://localhost:${PORT}`, URL2 = `http://localhost:${PORT + 1}`, relays = [];
const startRelay = i => relays[i] = start(bin, ['relay', '-listen', `127.0.0.1:${PORT + i}`, '-stun', i ? '' : '127.0.0.1:13478', '-certs', `${dir}/relay${i}`]);

function computer(name, display) {
  const env = { DISPLAY: display, HOPHOME_DIR: `${dir}/${name}`, HOP_KEEP_DISPLAY: '1', HOME: `${dir}/${name}-home`, XDG_RUNTIME_DIR: `${dir}/${name}-run` }, out = `${dir}/${name}.txt`, c = { name, env, out };
  mkdirSync(env.HOME + '/Documents', { recursive: true }); mkdirSync(env.XDG_RUNTIME_DIR, { mode: 0o700 }); start('Xvfb', [display, '-screen', '0', '1280x800x24', '-ac', '-noreset']);
  c.cli = (...a) => execFileSync(bin, a, { env: { ...process.env, ...env }, encoding: 'utf8' });
  c.x = (...a) => execFileSync('xdotool', a, { env: { ...process.env, ...env }, encoding: 'utf8' });
  c.boot = async () => { await until('屏幕', () => { try { c.x('getmouselocation'); return 1; } catch { } }); start('xterm', ['-geometry', '200x55+0+0', '-bg', '#12305a', '-fg', 'white', '-e', `echo ${name}; cat > ${out}`], env); c.cli('setup', '-relay', URL_ + ',' + URL2, '-stun', 'stun:127.0.0.1:13478', '-name', name); c.run = start(bin, ['run'], env); c.link = await until('配对链接', () => c.run.log.match(/http\S+#p=\S+/)?.[0]); await until('挂号', () => c.run.log.includes('已连上中继')); };
  return c;
}
const path = p => p.evaluate(() => hop.s?.cur?.kind);
const texts = f => existsSync(f) ? readFileSync(f, 'utf8') : '';
let browser; const errs = [];
try {
  startRelay(0); startRelay(1); await sleep(300);
  const A = computer('书房电脑', ':71'), B = computer('办公室电脑', ':72'); await Promise.all([A.boot(), B.boot()]);
  browser = await chromium.launch({ args: ['--disable-features=WebRtcHideLocalIpsWithMdns'] });
  const ctx = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 800 }, permissions: ['clipboard-read', 'clipboard-write'] }), page = await ctx.newPage();
  page.on('pageerror', e => errs.push(e.message)); page.on('console', m => m.type() === 'error' && errs.push(m.text()));

  await page.goto(A.link); await page.getByRole('button', { name: '现在连接' }).waitFor(); assert(!page.url().includes('#p=')); ok('扫码链接配对，口令随即从地址栏去掉');
  if (shots) await page.screenshot({ path: shots + '/paired.png' });
  await page.getByRole('button', { name: '现在连接' }).click(); await page.waitForFunction(() => hop.info.w === 1280);
  const blue = () => page.evaluate(() => { const c = document.getElementById('cv'), g = c.getContext('2d'); if (!g || !c.width) return; const d = g.getImageData(700, 600, 1, 1).data; return d[2] > d[0] + 30 && d[2] > 60; });
  await until('画面', blue); ok('看到远程画面：' + await page.evaluate(() => hop.info.name));

  await until('两台中继', () => page.evaluate(() => [...hop.s.paths.values()].filter(p => p.kind === 'relay').length === 2)); ok('同时接着两台中继');
  await until('直连', async () => await path(page) === 'direct', 20000); ok('自动换成直连');
  await page.mouse.move(640, 400); await until('鼠标', () => A.x('getmouselocation').startsWith('x:640 y:400')); ok('鼠标位置一致');
  await page.mouse.click(640, 400); await page.keyboard.type('hello hophome'); await page.keyboard.press('Enter'); await until('键盘', () => texts(A.out).includes('hello hophome\n')); ok('键盘输入一致');
  if (shots) { await page.waitForTimeout(1500); await page.getByRole('button', { name: /直连/ }).click(); await page.waitForTimeout(300); await page.screenshot({ path: shots + '/desktop.png' }); await page.mouse.click(300, 700); }
  execFileSync('sh', ['-c', 'printf 从远程复制 | xclip -selection clipboard'], { env: { ...process.env, ...A.env }, stdio: 'ignore' }); await until('剪贴板', () => page.evaluate(async () => { try { return await navigator.clipboard.readText() === '从远程复制'; } catch { } })); ok('剪贴板从远程到本机');
  await page.evaluate(() => { const d = new DataTransfer(); d.setData('text/plain', '从本机粘贴'); dispatchEvent(new ClipboardEvent('paste', { clipboardData: d })); }); await until('粘贴', () => { try { return execFileSync('xclip', ['-selection', 'clipboard', '-o'], { env: { ...process.env, ...A.env }, encoding: 'utf8' }) === '从本机粘贴'; } catch { } }); ok('剪贴板从本机到远程');

  await page.evaluate(() => [...hop.s.paths.values()].find(p => p.kind === 'direct').close()); await until('回到中继', async () => await path(page) === 'relay'); await page.keyboard.type('after switch'); await page.keyboard.press('Enter'); await until('换线后键盘', () => texts(A.out).includes('after switch\n')); ok('直连断掉后自动回到中继，会话没断');
  const used = await page.evaluate(() => hop.s.cur.url), i = used === URL_ ? 0 : 1; relays[i].kill(); await until('换到另一台中继', () => page.evaluate(u => hop.s?.cur?.kind === 'relay' && hop.s.cur.url !== u, used)); await page.keyboard.type('other relay'); await page.keyboard.press('Enter'); await until('换中继后键盘', () => texts(A.out).includes('other relay\n')); ok('关掉正在用的中继，自动换到另一台，会话没断');
  await page.getByRole('button', { name: '断开' }).click(); await page.locator('.pc').getByRole('button', { name: '连接' }).click(); await page.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); ok('只剩一台中继时，照样能连上'); startRelay(i); await until('补上断掉的线路', () => page.evaluate(() => [...hop.s.paths.values()].filter(p => p.kind === 'relay').length === 2), 60000); ok('中继恢复后，自动补上线路');

  await page.getByRole('button', { name: '断开' }).click(); await page.goto('about:blank'); await page.goto(B.link); await page.getByRole('button', { name: '稍后' }).click(); assert.equal(await page.locator('.pc').count(), 2); if (shots) await page.screenshot({ path: shots + '/list.png' });
  /* 让直连不通，看它会不会自己改走另一台电脑 */
  await page.addInitScript(() => { const f = RTCPeerConnection.prototype.setRemoteDescription; let n = 0; RTCPeerConnection.prototype.setRemoteDescription = function (d) { return n++ ? f.call(this, d) : new Promise(() => { }); }; });
  await page.reload(); await page.locator('.pc', { hasText: A.name }).getByRole('button', { name: '连接' }).click(); await until('经自己的电脑', async () => await path(page) === 'own', 40000); await page.mouse.click(640, 400); await page.keyboard.type('via own'); await page.keyboard.press('Enter'); await until('经自己的电脑打字', () => texts(A.out).includes('via own\n')); assert(B.cli('log').includes('借用网络中转')); ok('直连不通时，自动经自己的另一台电脑');

  await until('和借路的电脑也直连', () => page.evaluate(() => hop.helpers[0]?.cur?.kind === 'direct')); relays.forEach(r => r.kill()); await sleep(500); assert.equal(await path(page), 'own'); await page.keyboard.type('no relay'); await page.keyboard.press('Enter'); await until('中继关掉后打字', () => texts(A.out).includes('no relay\n')); ok('所有中继都关掉，正在进行的远程不受影响'); const seen = A.run.log.length; startRelay(0); startRelay(1); await until('重新挂号', () => A.run.log.slice(seen).split('已连上中继').length > 2, 40000);

  const hop_view = () => page.evaluate(() => hop.view); const id = A.cli('devices').split(' ')[0]; A.cli('allow', id, 'view'); await until('重连成只能看', async () => await page.evaluate(() => hop.s && hop.info.w && document.getElementById('state').hidden) && await hop_view(), 30000);
  await page.mouse.move(100, 100); await page.evaluate(() => hop.s.send(new Uint8Array([2, ...new TextEncoder().encode('{"t":"mm","x":5,"y":5}')]))); await sleep(500); assert(!A.x('getmouselocation').startsWith('x:5 y:5')); ok('改成只能看以后，伪造的操作也不起作用');
  A.cli('remove', id); await until('移除后连不上', () => page.getByText('可能已经移除了这台设备').isVisible(), 30000); ok('移除设备后立刻断开，也不能再连');

  const phone = await browser.newContext({ ...devices['iPhone 14'], locale: 'zh-CN' }), m = await phone.newPage(); m.on('pageerror', e => errs.push(e.message)); const link = A.cli('pair').match(/http\S+#p=\S+/)[0]; await m.goto(link); await m.getByRole('button', { name: '现在连接' }).tap(); await m.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); await sleep(1500);
  const cdp = await phone.newCDPSession(m), t = (type, ...p) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: p.map(([x, y], id) => ({ x, y, id })) }), pos = () => A.x('getmouselocation').match(/x:(\d+) y:(\d+)/).slice(1).map(Number);
  const p0 = pos(); await t('touchStart', [100, 400]); for (let i = 1; i <= 8; i++) await t('touchMove', [100 + i * 8, 400]); await t('touchEnd'); await until('触屏移动', () => pos()[0] > p0[0] + 40); ok('手机上滑动移动光标');
  const k0 = await m.evaluate(() => document.getElementById('cv').style.transform); await t('touchStart', [150, 400], [240, 400]); for (let i = 1; i <= 8; i++) await t('touchMove', [150 - i * 6, 400], [240 + i * 6, 400]); await t('touchEnd'); assert.notEqual(await m.evaluate(() => document.getElementById('cv').style.transform), k0); ok('捏合放大');
  A.x('mousemove', '640', '400'); await m.locator('#ime').evaluate(e => { e.focus(); e.value = '中文 ok'; e.dispatchEvent(new InputEvent('input')); e.value = '\n'; e.dispatchEvent(new InputEvent('input')); }); await until('手机打字', () => texts(A.out).includes(' ok\n')); ok('手机键盘输入'); if (shots) await m.screenshot({ path: shots + '/phone.png' });

  /* 声音：在电脑上放一段，看浏览器有没有收到并解出来 */
  start('pulseaudio', ['-n', '--exit-idle-time=-1', '--daemonize=no', '-L', 'module-null-sink', '-L', 'module-native-protocol-unix'], A.env); await sleep(1000); const wav = `${dir}/a.raw`, pcm = Buffer.alloc(48000 * 4 * 20); for (let n = 0; n < pcm.length / 4; n++) { const v = Math.round(Math.sin(n / 48000 * 440 * 2 * Math.PI) * 9000); pcm.writeInt16LE(v, n * 4); pcm.writeInt16LE(v, n * 4 + 2); } writeFileSync(wav, pcm);
  await m.getByRole('button', { name: '声音' }).tap(); start('pacat', ['--raw', '--format=s16le', '--rate=48000', '--channels=2', wav], A.env); await until('声音', () => m.evaluate(() => hop.snd.got > 50 && hop.snd.peak > .05)); ok('听到电脑上的声音'); await m.getByRole('button', { name: '声音' }).tap(); await m.getByRole('button', { name: '断开' }).tap();

  /* 新设备提醒，和用另一台设备移除 */
  await page.goto('about:blank'); await page.goto(A.cli('pair').match(/http\S+#p=\S+/)[0]); await page.getByRole('button', { name: '稍后' }).click(); const card = page.locator('.pc', { hasText: A.name });
  await m.locator('.pc').getByRole('button', { name: '文件' }).tap(); await m.getByText('配对了一台新设备').waitFor(); if (shots) await m.screenshot({ path: shots + '/newdevice.png' }); await m.getByRole('button', { name: '是我', exact: true }).tap(); ok('另一台设备收到新设备提醒');

  /* 文件 */
  const data = randomBytes(5 << 20 | 77); await card.getByRole('button', { name: '文件' }).click(); await page.getByRole('button', { name: '文稿' }).click(); await page.getByText('这里是空的').waitFor(); const input = page.locator('#sbody input[type=file]');
  await input.setInputFiles({ name: '照片 1.jpg', mimeType: 'image/jpeg', buffer: data }); await page.getByText('已上传').waitFor(); assert(readFileSync(A.env.HOME + '/Documents/照片 1.jpg').equals(data)); ok('上传文件，内容一致');
  const [dl] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: '照片 1.jpg' }).click()]); assert(readFileSync(await dl.path()).equals(data)); ok('下载文件，内容一致'); if (shots) await page.screenshot({ path: shots + '/files.png' });
  await input.setInputFiles({ name: '照片 1.jpg', mimeType: 'image/jpeg', buffer: data }); await page.getByRole('button', { name: '跳过' }).click(); await page.getByRole('button', { name: '改名' }).click(); await page.locator('form.item input').fill('b.jpg'); await page.keyboard.press('Enter'); await until('改名', () => existsSync(A.env.HOME + '/Documents/b.jpg')); await page.getByRole('button', { name: '删除' }).click(); await page.getByRole('button', { name: '确定删除？' }).click(); await until('删除', () => !existsSync(A.env.HOME + '/Documents/b.jpg')); ok('同名提醒、改名、删除'); await page.getByRole('button', { name: '关闭' }).click();

  /* 终端 */
  await card.getByRole('button', { name: '终端' }).click(); await page.locator('.xterm-screen').waitFor(); await page.waitForTimeout(500); await page.keyboard.type('echo $((6*7))x; pwd'); await page.keyboard.press('Enter'); await until('终端输出', async () => (await page.locator('.xterm-rows').innerText()).includes('42x')); ok('终端能用'); if (shots) await page.screenshot({ path: shots + '/term.png' });
  await page.keyboard.type('exit'); await page.keyboard.press('Enter'); await until('终端退出', async () => (await page.locator('.xterm-rows').innerText()).includes('终端已经结束')); await page.getByRole('button', { name: '关闭' }).click();

  /* 手机丢了：在电脑的浏览器里移除它 */
  await card.getByRole('button', { name: '已配对的设备' }).click(); await page.getByText('（这台）').waitFor(); if (shots) await page.screenshot({ path: shots + '/devices.png' }); await page.locator('.dev').getByRole('button').click(); await page.getByRole('button', { name: '确定移除？' }).click(); await until('移除', async () => await page.locator('.dev').count() === 1); await page.getByRole('button', { name: '完成' }).click(); assert.equal(A.cli('devices').trim().split('\n').length, 1);
  await until('手机被断开', () => m.locator('#sbody .bad').isVisible(), 20000); ok('用另一台设备移除丢失的手机，它马上断开');

  /* 不在电脑旁边，让另一台设备连上所有电脑；那台设备用程序自带的界面 */
  start(bin, ['open', '-no-browser', '-port', '18499'], B.env); await page.getByRole('button', { name: '让另一台设备也能连' }).click(); await page.locator('.qr').waitFor(); if (shots) await page.screenshot({ path: shots + '/invite.png' }); await page.getByRole('button', { name: '复制链接' }).click(); await sleep(300); const all = await page.evaluate(() => navigator.clipboard.readText()); await page.getByRole('button', { name: '完成' }).click();
  const x3 = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 800 } }), q3 = await x3.newPage(); q3.on('pageerror', e => errs.push(e.message)); await q3.goto('http://localhost:18499'); await q3.locator('#link').fill(all); await q3.getByRole('button', { name: '配对', exact: true }).click(); await q3.getByRole('button', { name: '知道了' }).click(); assert.equal(await q3.locator('.pc').count(), 2);
  await q3.locator('.pc', { hasText: B.name }).getByRole('button', { name: '连接' }).click(); await q3.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); await x3.close(); ok('用一台设备请另一台进来，一次连上两台电脑；程序自带的界面能用'); A.cli('remove', A.cli('devices').trim().split('\n').at(-1).split(' ')[0]); B.cli('remove', B.cli('devices').trim().split('\n').at(-1).split(' ')[0]); await page.reload();

  /* 临时协助 */
  const h = start(bin, ['help'], B.env), hl = await until('协助链接', () => h.log.match(/http\S+#p=\S+/)?.[0], 30000), e2 = await browser.newContext({ locale: 'en-US', viewport: { width: 1280, height: 800 } }), g = await e2.newPage(); g.on('pageerror', e => errs.push(e.message)); await sleep(1500); await g.goto(hl); await g.getByText('Waiting for approval').waitFor(); await until('询问', () => h.log.includes('想看到并操作这台电脑')); await sleep(300); assert(!await g.evaluate(() => hop.info.w)); h.stdin.write('y\n'); await g.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); await until('协助画面', () => g.evaluate(() => { const d = document.getElementById('cv').getContext('2d').getImageData(700, 600, 1, 1).data; return d[2] > d[0] + 30; })); ok('临时协助：同意以后才看到画面'); if (shots) await g.screenshot({ path: shots + '/help-en.png' });
  assert(await g.locator('#dfiles').isHidden() && await g.locator('#dterm').isHidden()); await g.getByRole('button', { name: 'Disconnect' }).click(); await until('协助结束', () => h.exitCode !== null); assert.equal(await g.locator('.pc').count(), 0); assert.equal(B.cli('devices').trim().split('\n').length, 1); await g.getByText('No computers paired yet').waitFor(); ok('结束后两边都没留下记录；英文界面正常'); if (shots) await g.screenshot({ path: shots + '/home-en.png' });

  assert.deepEqual(errs.filter(e => !/WebSocket|ERR_CONNECTION/.test(e)), []); ok('网页没有报错');
} catch (e) { console.error('✗', e, errs); for (const k of kids) if (k.log) console.error('---', k.spawnargs.join(' ').slice(0, 120), '\n' + k.log.replace(/.*[█▀▄].*\n/g, '').slice(-1500)); const p = browser?.contexts()[0]?.pages()[0]; if (p) { console.error(await p.evaluate(() => ({ t: document.getElementById('state')?.innerText, p: [...(window.hop?.s?.paths.values() || [])].map(x => [x.kind, x.rtt]), i: hop.info })).catch(String)); if (shots) await p.screenshot({ path: shots + '/fail.png' }); } process.exitCode = 1; }
finally { await browser?.close(); for (const k of kids) k.kill(); }

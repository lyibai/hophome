// 从头到尾走一遍：真的中继、两台「电脑」（各有一个虚拟屏幕）、真的浏览器。
// 需要 Linux、Xvfb、xterm、xclip、xdotool、pulseaudio 和 Playwright。用法：go build -o /tmp/hophome ./cmd/hophome && node test/e2e.mjs /tmp/hophome [截图目录]
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync, existsSync, mkdirSync, rmSync } from 'node:fs';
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
  browser = await chromium.launch({ args: ['--disable-features=WebRtcHideLocalIpsWithMdns'], env: { ...process.env, LC_ALL: 'C.UTF-8' } }) /* 没有这个，浏览器打不开中文名的文件 */;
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

  const phone = await browser.newContext({ ...devices['iPhone 14'], locale: 'zh-CN', permissions: ['clipboard-read', 'clipboard-write'] }), m = await phone.newPage(); m.on('pageerror', e => errs.push(e.message)); const link = A.cli('pair').match(/http\S+#p=\S+/)[0]; await m.goto(link); await m.getByRole('button', { name: '现在连接' }).tap(); await m.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); await sleep(1500);
  const cdp = await phone.newCDPSession(m), t = (type, ...p) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: p.map(([x, y], id) => ({ x, y, id })) }), pos = () => A.x('getmouselocation').match(/x:(\d+) y:(\d+)/).slice(1).map(Number);
  const p0 = pos(); await t('touchStart', [100, 400]); for (let i = 1; i <= 8; i++) await t('touchMove', [100 + i * 8, 400]); await t('touchEnd'); await until('触屏移动', () => pos()[0] > p0[0] + 40); ok('手机上滑动移动光标');
  const k0 = await m.evaluate(() => document.getElementById('cv').style.transform); await t('touchStart', [150, 400], [240, 400]); for (let i = 1; i <= 8; i++) await t('touchMove', [150 - i * 6, 400], [240 + i * 6, 400]); await t('touchEnd'); assert.notEqual(await m.evaluate(() => document.getElementById('cv').style.transform), k0); ok('捏合放大');
  A.x('mousemove', '640', '400'); await m.locator('#ime').evaluate(e => { e.focus(); e.value = '中文 ok'; e.dispatchEvent(new InputEvent('input')); e.value = '\n'; e.dispatchEvent(new InputEvent('input')); }); await until('手机打字', () => texts(A.out).includes(' ok\n')); ok('手机键盘输入');
  /* 手机键盘上没有的键、退格、被键盘挡住的画面、长按、直接点 */
  const sent = () => m.evaluate(() => { const r = window.sent || []; window.sent = []; return r; }); await m.evaluate(() => { const s = hop.s, f = s.send.bind(s); window.sent = []; s.send = b => { if (b[0] === 2) { const j = JSON.parse(new TextDecoder().decode(b.subarray(1))); if (['key', 'mb', 'wheel', 'text'].includes(j.t)) window.sent.push(j.t === 'key' ? (j.d ? '+' : '-') + j.c : j.t === 'mb' ? (j.d ? '+m' : '-m') + j.b : j.t); } f(b); }; });
  const type = v => m.locator('#ime').evaluate((e, v) => { e.value = v; e.dispatchEvent(new InputEvent('input')); }, v), key = n => m.locator('#keys').getByRole('button', { name: n, exact: true }).tap();
  await key('Ctrl'); await type('a'); assert.deepEqual(await sent(), ['+ControlLeft', '+KeyA', '-KeyA', '-ControlLeft']); await key('Alt'); await key('Tab'); assert.deepEqual(await sent(), ['+AltLeft', '+Tab', '-Tab', '-AltLeft']); await type(''); assert.deepEqual(await sent(), ['+Backspace', '-Backspace']); ok('手机上的组合键和退格');
  await m.evaluate(() => navigator.clipboard.writeText('手机上复制的')); await key('粘贴'); await sleep(400); assert.deepEqual((await sent()).slice(0, 2), ['+ControlLeft', '+KeyV']); ok('把手机上复制的粘贴过去');
  if (shots) await m.screenshot({ path: shots + '/keys.png' }); const box = () => m.evaluate(() => { const r = document.getElementById('rc').getBoundingClientRect(), k = document.getElementById('keys').getBoundingClientRect(); return [r.top, k.bottom, k.top]; });
  await m.evaluate(() => { Object.defineProperty(visualViewport, 'height', { value: 330, configurable: true }); visualViewport.dispatchEvent(new Event('resize')); }); { const [y, b, top] = await box(); assert(Math.abs(b - 330) < 2, '快捷键栏没有贴着键盘：' + b); assert(y > 0 && y < top, `光标被挡住了：${y}`); } if (shots) await m.screenshot({ path: shots + '/keyboard.png' }); await m.evaluate(() => { delete visualViewport.height; visualViewport.dispatchEvent(new Event('resize')); document.activeElement.blur(); }); ok('弹出键盘时画面让开');
  await sent(); await t('touchStart', [150, 420]); await sleep(650); await t('touchEnd'); assert.deepEqual(await sent(), ['+m2', '-m2']); ok('长按是右键');
  await m.getByRole('button', { name: '手势' }).tap(); await m.getByRole('button', { name: '直接点', exact: true }).tap(); if (shots) await m.screenshot({ path: shots + '/gestures.png' }); await m.getByRole('button', { name: '知道了' }).tap(); await sent();
  { const r = await m.locator('#cv').boundingBox(), px = Math.round(Math.max(20, r.x + r.width * .25 > 370 ? 200 : r.x + r.width * .25)), py = Math.round(r.y + r.height / 2); await t('touchStart', [px, py]); await t('touchEnd'); await until('点到的位置', () => { const [x, y] = pos(); return Math.abs(x - (px - r.x) / r.width * 1280) < 4 && Math.abs(y - (py - r.y) / r.height * 800) < 4; }); assert.deepEqual(await sent(), ['+m0', '-m0']);
    await t('touchStart', [px, py]); for (let i = 1; i <= 6; i++) await t('touchMove', [px, py - i * 10]); await t('touchEnd'); await sleep(100); assert((await sent()).every(x => x === 'wheel')); await t('touchStart', [px, py]); await sleep(650); for (let i = 1; i <= 4; i++) await t('touchMove', [px + i * 10, py]); await t('touchEnd'); assert.deepEqual(await sent(), ['+m0', '-m0']); ok('直接点：点哪里就是哪里，滑动滚动，长按拖动'); }
  await sleep(400); /* 紧接着上一次触摸点，浏览器有时会当成同一个手势 */ await m.getByRole('button', { name: '手势' }).tap(); await m.getByRole('button', { name: '触控板', exact: true }).tap(); await m.getByRole('button', { name: '知道了' }).tap();
  if (shots) await m.screenshot({ path: shots + '/phone.png' });

  /* 声音：在电脑上放一段，看浏览器有没有收到并解出来 */
  start('pulseaudio', ['-n', '--exit-idle-time=-1', '--daemonize=no', '-L', 'module-null-sink', '-L', 'module-native-protocol-unix'], A.env); await sleep(1000); const wav = `${dir}/a.raw`, pcm = Buffer.alloc(48000 * 4 * 20); for (let n = 0; n < pcm.length / 4; n++) { const v = Math.round(Math.sin(n / 48000 * 440 * 2 * Math.PI) * 9000); pcm.writeInt16LE(v, n * 4); pcm.writeInt16LE(v, n * 4 + 2); } writeFileSync(wav, pcm);
  await m.getByRole('button', { name: '声音' }).tap(); start('pacat', ['--raw', '--format=s16le', '--rate=48000', '--channels=2', wav], A.env); await until('声音', () => m.evaluate(() => hop.snd.got > 50 && hop.snd.peak > .05)); ok('听到电脑上的声音'); await m.getByRole('button', { name: '声音' }).tap(); await m.getByRole('button', { name: '断开' }).tap();

  /* 新设备提醒，和用另一台设备移除 */
  await page.goto('about:blank'); await page.goto(A.cli('pair').match(/http\S+#p=\S+/)[0]); await page.getByRole('button', { name: '稍后' }).click(); const card = page.locator('.pc', { hasText: A.name });
  await m.locator('.pc').getByRole('button', { name: '文件' }).tap(); await m.getByText('配对了一台新设备').waitFor(); if (shots) await m.screenshot({ path: shots + '/newdevice.png' }); await m.getByRole('button', { name: '是我', exact: true }).tap(); ok('另一台设备收到新设备提醒');

  /* 文件 */
  const data = randomBytes(5 << 20 | 77); await card.getByRole('button', { name: '文件' }).click(); await page.getByRole('button', { name: '文稿' }).click(); await page.getByText('这里是空的').waitFor(); const input = page.locator('#sbody input[type=file]:not([webkitdirectory])');
  await input.setInputFiles({ name: '照片 1.jpg', mimeType: 'image/jpeg', buffer: data }); await page.getByText('已上传').waitFor(); assert(readFileSync(A.env.HOME + '/Documents/照片 1.jpg').equals(data)); ok('上传文件，内容一致');
  const [dl] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: '照片 1.jpg' }).click()]); assert(readFileSync(await dl.path()).equals(data)); ok('下载文件，内容一致'); if (shots) await page.screenshot({ path: shots + '/files.png' });
  await input.setInputFiles({ name: '照片 1.jpg', mimeType: 'image/jpeg', buffer: data }); await page.getByRole('button', { name: '跳过' }).click(); await page.locator('#sbody').getByRole('button', { name: '改名' }).click(); await page.locator('form.item input').fill('b.jpg'); await page.keyboard.press('Enter'); await until('改名', () => existsSync(A.env.HOME + '/Documents/b.jpg')); await page.getByRole('button', { name: '删除' }).click(); await page.getByRole('button', { name: '确定删除？' }).click(); await until('删除', () => !existsSync(A.env.HOME + '/Documents/b.jpg')); ok('同名提醒、改名、删除'); await page.getByRole('button', { name: '关闭' }).click();

  /* 传到一半断线，自动接上，从断的地方继续 */
  const cut = async (what, n) => { await until(what + '开始', () => page.evaluate(n => { const b = document.querySelector('#sbody progress'); return b && b.value > n; }, n)); await page.evaluate(() => hop.sheet.s.close()); }, watch = () => page.evaluate(() => { const f = hop.sheet.ui, o = f.ask.bind(f); window.asked = []; f.ask = (m, on, j) => { const go = on?.go; window.asked.push(m); return o(m, go ? { ...on, go: r => { m.from = r.at; return go(r); } } : on, j); }; });
  const big = randomBytes(90 << 20); await card.getByRole('button', { name: '文件' }).click(); await page.getByRole('button', { name: '文稿' }).click(); await page.getByText('这里是空的').waitFor(); await watch(); writeFileSync(`${dir}/大.bin`, big); await input.setInputFiles(`${dir}/大.bin`); await cut('上传', 4 << 20); await page.getByText('已上传').waitFor({ timeout: 60000 }); assert(readFileSync(A.env.HOME + '/Documents/大.bin').equals(big)); { const p = (await page.evaluate(() => window.asked)).filter(x => x.t === 'put'); assert(p.length === 2 && p[1].from > 0, JSON.stringify(p)); } ok('上传到一半断线，自动从断的地方接着传');
  await page.evaluate(() => { window.asked = []; delete window.showSaveFilePicker; window.showSaveFilePicker = undefined; }); const [d2] = await Promise.all([page.waitForEvent('download', { timeout: 60000 }), page.getByRole('button', { name: '大.bin' }).click().then(() => cut('下载', 4 << 20))]); assert(readFileSync(await d2.path()).equals(big)); { const p = (await page.evaluate(() => window.asked)).filter(x => x.t === 'get'); assert(p.length === 2 && p[1].at > 0, JSON.stringify(p)); } ok('下载到一半断线，也接着传'); rmSync(A.env.HOME + '/Documents/大.bin');

  /* 整个文件夹 */
  mkdirSync(`${dir}/旅行/第一天`, { recursive: true }); for (let i = 0; i < 12; i++) writeFileSync(`${dir}/旅行/第一天/${i}.txt`, '内容' + i); writeFileSync(`${dir}/旅行/目录.txt`, '目录'); await page.locator('#sbody input[webkitdirectory]').setInputFiles(`${dir}/旅行`); await page.getByText('已上传 13 个文件').waitFor(); assert.equal(readFileSync(A.env.HOME + '/Documents/旅行/第一天/11.txt', 'utf8'), '内容11'); ok('上传整个文件夹');
  if (shots) await page.screenshot({ path: shots + '/folder.png' }); const [zip] = await Promise.all([page.waitForEvent('download'), page.locator('.item', { hasText: '旅行' }).getByRole('button', { name: '下载' }).click()]); assert.equal(zip.suggestedFilename(), '旅行.zip'); writeFileSync(`${dir}/t.zip`, readFileSync(await zip.path())); assert.equal(execFileSync('python3', ['-c', 'import zipfile,sys; z=zipfile.ZipFile(sys.argv[1]); assert z.testzip() is None; print(len([n for n in z.namelist() if n.endswith(".txt")]), z.read("旅行/第一天/3.txt").decode())', `${dir}/t.zip`], { encoding: 'utf8', env: { ...process.env, PYTHONIOENCODING: 'utf8' } }).trim(), '13 内容3'); ok('文件夹打包下载');

  /* 把文件拖到画面上 */
  await page.getByRole('button', { name: '关闭' }).click(); await card.getByRole('button', { name: '连接' }).click(); await page.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); await page.evaluate(() => { const d = new DataTransfer(); d.items.add(new File(['拖过来的'], '拖.txt')); document.getElementById('stage').dispatchEvent(new DragEvent('drop', { dataTransfer: d, bubbles: true, cancelable: true })); }); await page.getByText('已上传').waitFor(); assert.equal(await until('拖过来的文件', () => ['Downloads', '.'].map(x => `${A.env.HOME}/${x}/拖.txt`).find(existsSync)).then(p => readFileSync(p, 'utf8')), '拖过来的'); ok('把文件拖到画面上就传过去'); await page.getByRole('button', { name: '关闭' }).click(); await page.getByRole('button', { name: '断开' }).click();

  /* 终端 */
  await card.getByRole('button', { name: '终端' }).click(); await page.locator('.xterm-screen').waitFor(); await page.waitForTimeout(500); await page.keyboard.type('echo $((6*7))x; pwd'); await page.keyboard.press('Enter'); await until('终端输出', async () => (await page.locator('.xterm-rows').innerText()).includes('42x')); ok('终端能用'); if (shots) await page.screenshot({ path: shots + '/term.png' });
  { const see = t => until('终端里的 ' + t, async () => (await page.locator('.xterm-rows').innerText()).includes(t), 20000); await page.keyboard.type('v=$((50+1)); sleep 3; echo done$v'); await page.keyboard.press('Enter'); await sleep(300); await page.evaluate(() => hop.sheet.s.close()); for (const t of ['正在重连', '终端已接回']) await until(t, async () => (await page.locator('body').innerText()).includes(t), 20000); await see('done51'); await page.locator('.xterm-screen').click(); await page.keyboard.type('echo again$v'); await page.keyboard.press('Enter'); await see('again51'); ok('终端断线后自动接回，命令没有中断'); }
  await page.keyboard.type('exit'); await page.keyboard.press('Enter'); await until('终端退出', async () => (await page.locator('.xterm-rows').innerText()).includes('终端已经结束')); await page.getByRole('button', { name: '关闭' }).click();

  /* 改名和连接记录 */
  const put = async v => { await page.locator('#dcard input').fill(v); await page.locator('#dcard').getByRole('button', { name: '保存' }).click(); }; await card.getByRole('button', { name: '改名' }).click(); await put('书房'); await page.locator('.pc b', { hasText: /^书房/ }).waitFor(); await page.reload(); const now_ = page.locator('.pc', { hasText: '书房' });
  await now_.getByRole('button', { name: '已配对的设备' }).click(); await page.locator('.dev', { hasText: '（这台）' }).getByRole('button', { name: '改名' }).click(); await put('公司电脑'); await page.getByText('公司电脑（这台）').waitFor(); assert(A.cli('devices').includes('公司电脑'));
  await page.getByRole('button', { name: '连接记录' }).click(); await page.getByText('结束：终端').first().waitFor(); if (shots) await page.screenshot({ path: shots + '/log.png' }); await page.getByRole('button', { name: '完成' }).click(); await page.getByText('公司电脑（这台）').waitFor(); await page.getByRole('button', { name: '完成' }).click();
  await now_.getByRole('button', { name: '改名' }).click(); await put(''); await now_.getByRole('button', { name: '已配对的设备' }).click(); await page.getByRole('button', { name: '完成' }).click(); await page.locator('.pc b', { hasText: A.name }).waitFor(); ok('给电脑和设备改名；在浏览器里看连接记录');

  /* 手机丢了：在电脑的浏览器里移除它 */
  await card.getByRole('button', { name: '已配对的设备' }).click(); await page.getByText('（这台）').waitFor(); if (shots) await page.screenshot({ path: shots + '/devices.png' }); await page.locator('.dev').getByRole('button', { name: '移除' }).click(); await page.getByRole('button', { name: '确定移除？' }).click(); await until('移除', async () => await page.locator('.dev').count() === 1); await page.getByRole('button', { name: '完成' }).click(); assert.equal(A.cli('devices').trim().split('\n').length, 1);
  await until('手机被断开', () => m.locator('#sbody .bad').isVisible(), 20000); ok('用另一台设备移除丢失的手机，它马上断开');

  /* 不在电脑旁边，让另一台设备连上所有电脑；那台设备用程序自带的界面 */
  start(bin, ['open', '-no-browser', '-port', '18499'], B.env); await page.getByRole('button', { name: '让另一台设备也能连' }).click(); await page.locator('.qr').waitFor(); if (shots) await page.screenshot({ path: shots + '/invite.png' }); await page.getByRole('button', { name: '复制链接' }).click(); await sleep(300); const all = await page.evaluate(() => navigator.clipboard.readText()); await page.getByRole('button', { name: '完成' }).click();
  const x3 = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 800 } }), q3 = await x3.newPage(); q3.on('pageerror', e => errs.push(e.message)); await q3.goto('http://localhost:18499'); await q3.locator('#link').fill(all); await q3.getByRole('button', { name: '配对', exact: true }).click(); await q3.getByRole('button', { name: '知道了' }).click(); assert.equal(await q3.locator('.pc').count(), 2);
  await q3.locator('.pc', { hasText: B.name }).getByRole('button', { name: '连接' }).click(); await q3.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); await x3.close(); ok('用一台设备请另一台进来，一次连上两台电脑；程序自带的界面能用'); A.cli('remove', A.cli('devices').trim().split('\n').at(-1).split(' ')[0]); B.cli('remove', B.cli('devices').trim().split('\n').at(-1).split(' ')[0]); await page.reload();

  /* 在不在线；睡着的请另一台叫醒 */
  const sees = (c, t) => until(`${c.name} 显示${t}`, () => page.evaluate(([n, t]) => { document.dispatchEvent(new Event('visibilitychange')); return [...document.querySelectorAll('.pc b')].some(b => b.firstChild.textContent === n && b.querySelector('small')?.textContent === t); }, [c.name, t])); await sees(A, '在线'); await sees(B, '在线');
  A.run.kill(); await until('A 停下', () => A.run.exitCode !== null || A.run.signalCode); await sees(A, '不在线'); await sees(B, '在线'); ok('列表里能看到哪台在线'); if (shots) await page.screenshot({ path: shots + '/online.png' });
  await page.evaluate(n => { hop.pcs.find(p => p.name === n).w = ['00:00:5e:00:53:01']; }, A.name); await page.locator('.pc', { hasText: A.name }).getByRole('button', { name: '连接' }).click(); await page.getByRole('button', { name: '叫醒它' }).click({ timeout: 40000 }); if (await until('叫醒的结果', () => page.evaluate(() => /正在等|没有叫醒/.exec(document.getElementById('st1').textContent)?.[0]), 30000) === '正在等') {
    if (shots) await page.screenshot({ path: shots + '/wake.png' }); A.run = start(bin, ['run'], A.env); await page.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden, null, { timeout: 60000 }); assert(B.cli('log').includes('叫醒')); ok('请另一台叫醒它，醒来后自动连上'); await page.getByRole('button', { name: '断开' }).click();
  } else { A.run = start(bin, ['run'], A.env); console.log('- 这台机器没有内网地址，跳过叫醒'); await page.getByRole('button', { name: '返回' }).click(); }

  /* 临时协助 */
  const h = start(bin, ['help'], B.env), hl = await until('协助链接', () => h.log.match(/http\S+#p=\S+/)?.[0], 30000), e2 = await browser.newContext({ locale: 'en-US', viewport: { width: 1280, height: 800 } }), g = await e2.newPage(); g.on('pageerror', e => errs.push(e.message)); await sleep(1500); await g.goto(hl); await g.getByText('Waiting for approval').waitFor(); await until('询问', () => h.log.includes('想看到并操作这台电脑')); await sleep(300); assert(!await g.evaluate(() => hop.info.w)); h.stdin.write('y\n'); await g.waitForFunction(() => hop.info.w === 1280 && document.getElementById('state').hidden); await until('协助画面', () => g.evaluate(() => { const d = document.getElementById('cv').getContext('2d').getImageData(700, 600, 1, 1).data; return d[2] > d[0] + 30; })); ok('临时协助：同意以后才看到画面'); if (shots) await g.screenshot({ path: shots + '/help-en.png' });
  assert(await g.locator('#dfiles').isHidden() && await g.locator('#dterm').isHidden()); await g.getByRole('button', { name: 'Disconnect' }).click(); await until('协助结束', () => h.exitCode !== null); assert.equal(await g.locator('.pc').count(), 0); assert.equal(B.cli('devices').trim().split('\n').length, 1); await g.getByText('No computers paired yet').waitFor(); ok('结束后两边都没留下记录；英文界面正常'); if (shots) await g.screenshot({ path: shots + '/home-en.png' });

  assert.deepEqual(errs.filter(e => !/WebSocket|ERR_CONNECTION/.test(e)), []); ok('网页没有报错');
} catch (e) { console.error('✗', e, errs); for (const k of kids) if (k.log) console.error('---', k.spawnargs.join(' ').slice(0, 120), '\n' + k.log.replace(/.*[█▀▄].*\n/g, '').slice(-1500)); const p = browser?.contexts()[0]?.pages()[0]; if (p) { console.error(await p.evaluate(() => ({ t: document.getElementById('state')?.innerText, p: [...(window.hop?.s?.paths.values() || [])].map(x => [x.kind, x.rtt]), i: hop.info })).catch(String)); if (shots) await p.screenshot({ path: shots + '/fail.png' }); } process.exitCode = 1; }
finally { await browser?.close(); for (const k of kids) k.kill(); }

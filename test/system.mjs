// 在真的 Windows 上试系统服务：锁屏以后还能不能看到画面、能不能操作；文件和终端是不是登录用户的身份。
// 要用管理员身份运行。用法：node test/system.mjs <hophome.exe> [截图目录]
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, existsSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import assert from 'node:assert/strict';
const { chromium } = createRequire(import.meta.url)('playwright'), bin = resolve(process.argv[2]), shots = process.argv[3] || 'shots', dir = mkdtempSync(join(tmpdir(), 'sys-')), kids = [], sleep = ms => new Promise(r => setTimeout(r, ms));
mkdirSync(shots, { recursive: true }); process.env.HOPHOME_LANG = 'zh'; process.env.HOPHOME_DIR = join(dir, 'config'); const home = 'C:\\Program Files\\HopHome', exe = join(home, 'hophome.exe');
const start = (c, a) => { const p = spawn(c, a); p.log = ''; for (const s of [p.stdout, p.stderr]) s.on('data', b => p.log += b); kids.push(p); return p; }, run = (c, ...a) => execFileSync(c, a, { encoding: 'utf8', timeout: 60000 }), ps = s => { try { return run('powershell', '-NoProfile', '-Command', s + '; exit 0').trim(); } catch (e) { return '✗ ' + e.message.slice(0, 300); } };
const until = async (what, f, ms = 20000) => { for (const end = Date.now() + ms; Date.now() < end; await sleep(200)) { let v; try { v = await f(); } catch { } if (v) return v; } throw new Error('等不到：' + what); };
let failed = 0, browser, page; const item = async (n, f) => { try { const r = await f(); console.log('✓ ' + n + (typeof r === 'string' ? '：' + r : '')); } catch (e) { failed++; console.log('✗ ' + n + '：' + e.message.slice(0, 1500)); } };
const URL_ = 'http://localhost:18495', frame = () => page.evaluate(() => { const c = document.getElementById('cv'), d = c.getContext('2d').getImageData(0, 0, c.width, c.height).data; let h = 0; const s = new Set(); for (let i = 0; i < d.length; i += 4 * 499) { h = (h * 31 + (d[i] >> 4) + (d[i + 1] >> 4) * 16 + (d[i + 2] >> 4) * 256) | 0; s.add(d[i] >> 3 << 10 | d[i + 1] >> 3 << 5 | d[i + 2] >> 3); } return [h, s.size]; });
/* 画面缩小后写进记录，不用下载也能看 */
const show = async n => { await page.screenshot({ path: join(shots, n + '.png') }); if (process.env.CI) console.log(`图 ${n} ` + await page.evaluate(() => { const c = document.createElement('canvas'), v = document.getElementById('cv'); c.width = 640; c.height = 480; c.getContext('2d').drawImage(v, 0, 0, 640, 480); return c.toDataURL('image/jpeg', .4).split(',')[1]; })); };
const term = async cmd => { await page.locator('.pc').getByRole('button', { name: '终端' }).click(); await page.locator('.xterm-screen').waitFor(); const t = () => page.locator('.xterm-rows').innerText(); try { await until('提示符', async () => (await t()).includes('>'), 30000); await page.keyboard.type(cmd); await page.keyboard.press('Enter'); return (await until('输出', async () => (await t()).replace(/\s/g, '').match(/<<([^$<>]+)>>/)?.[1])); } finally { await page.getByRole('button', { name: '关闭' }).click(); } };
try {
  start(bin, ['relay', '-listen', '127.0.0.1:18495', '-stun', '', '-certs', join(dir, 'relay')]); await until('中继', async () => (await fetch(URL_ + '/v1/status')).ok);
  run(bin, 'setup', '-relay', URL_, '-stun', '', '-name', '系统服务'); const i = start(bin, ['install', '-system']); let link;
  await item('装成系统服务', async () => { link = await until('配对链接', () => i.log.match(/http\S+#p=\S+/)?.[0], 40000).catch(e => { throw new Error(e.message + '\n' + i.log); }); assert(!existsSync(join(process.env.HOPHOME_DIR, 'hophome.json')), '旧的密钥还留在普通程序能读的地方'); });
  await item('配置只有管理员能读写', () => { const a = ps(`(Get-Acl '${home}\\data\\hophome.json').Access | % { $_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value } | Sort -Unique`).split(/\s+/); assert.deepEqual(a.sort(), ['S-1-5-18', 'S-1-5-32-544']); return a.join(' '); });
  console.log('会话：\n' + ps('query session') + '\n当前用户 ' + ps('whoami') + '，UAC ' + ps("(Get-ItemProperty 'HKLM:\\SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Policies\\System').EnableLUA"));
  browser = await chromium.launch(); page = await (await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 800 } })).newPage(); await page.goto(link); await page.getByRole('button', { name: '稍后' }).click();
  const open = async () => { await page.locator('.pc').getByRole('button', { name: '连接' }).click(); await page.waitForFunction(() => hop.info.w > 0 && document.getElementById('state').hidden, null, { timeout: 40000 }); }; let ok = true;
  await item('画面', async () => { ok = false; await open(); ok = true; await until('有内容', async () => (await frame())[1] > 1); await show('desktop'); return page.evaluate(() => `${hop.info.name} ${hop.info.cap} ${hop.info.w}×${hop.info.h}`); });
  if (ok) {
    await item('离开时锁屏；锁上以后还能连上、看到、操作', async () => {
      const a = await frame(); await page.getByRole('button', { name: '离开时锁屏' }).click(); await page.getByRole('button', { name: '断开', exact: true }).click(); await until('断开后锁屏', () => ps('(Get-Process LogonUI -ErrorAction SilentlyContinue).Count') !== '0', 20000); await sleep(5000); await open(); await page.getByRole('button', { name: '离开时锁屏' }).click();
      await until('画面还在', () => page.evaluate(() => hop.s && document.getElementById('state').hidden)); const b = await frame(); await show('locked'); assert.notEqual(a[0], b[0], '画面没有变成锁屏');
      await page.mouse.click(640, 400); await page.keyboard.press('Space'); await sleep(4000); await page.keyboard.type('abc'); await sleep(2000); const c = await frame(); await show('typed'); assert.notEqual(b[0], c[0], '按键没有反应'); return '画面变了两次';
    });
    await item('代按 Ctrl+Alt+Del', async () => { const pol = () => ps("(Get-ItemProperty 'HKLM:\\SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Policies\\System').SoftwareSASGeneration"), was = pol(), a = await frame(); await page.locator('#sas').click(); await sleep(6000); const b = await frame(); await show('sas'); assert.notEqual(a[0], b[0], '画面没有变'); assert.equal(pol(), was, '系统策略没有改回去'); return `策略还是「${was}」`; });
    await page.evaluate(() => document.getElementById('bye').click());
  }
  await item('终端用登录用户的身份', async () => { const w = await term('Write-Output "<<$(whoami)>>"'); assert(!/system/i.test(w), w); assert.equal(w.toLowerCase().split('\\').pop(), ps('$env:USERNAME').toLowerCase()); return w.split('\\').pop(); });
  await item('终端断线后接回', async () => {
    await page.locator('.pc').getByRole('button', { name: '终端' }).click(); await page.locator('.xterm-screen').waitFor(); const t = () => page.locator('.xterm-rows').innerText(), say = async c => { await page.keyboard.type(c); await page.keyboard.press('Enter'); };
    try { await until('提示符', async () => (await t()).includes('>'), 30000); await say('$v = 50'); await sleep(500); await page.evaluate(() => hop.sheet.s.close()); await until('接回', async () => /已接回|reconnected/i.test(await page.locator('body').innerText()), 40000); await page.locator('.xterm-screen').click(); await say('echo "z$($v+1)z"'); await until('原来的命令行', async () => (await t()).includes('z51z')); } finally { await page.getByRole('button', { name: '关闭' }).click(); }
  });
  await item('文件用登录用户的身份', async () => { await page.locator('.pc').getByRole('button', { name: '文件' }).click(); await page.getByRole('button', { name: '个人文件夹' }).click(); await page.getByRole('button', { name: '新建文件夹' }).and(page.locator(':enabled')).waitFor(); await page.screenshot({ path: join(shots, 'files.png') }); await page.getByRole('button', { name: '关闭' }).click(); });
} catch (e) { failed++; console.log('✗ ' + e.stack); }
finally {
  if (failed) { try { console.log('--- 服务的记录\n' + readFileSync(join(home, 'data', 'hophome.log'), 'utf8').replace(/#p=\S+/g, '#p=…')); } catch (e) { console.log(e.message); } console.log(ps("Get-WinEvent -LogName System -MaxEvents 30 | ? { $_.Message -match 'HopHome' } | % { $_.Message }")); }
  await item('移除干净', async () => { run(exe, 'uninstall', '-purge'); assert(!existsSync(join(home, 'data'))); assert(!ps('Get-Service HopHome -ErrorAction SilentlyContinue')); });
  if (page) await item('普通方式遇到锁屏会说明原因', async () => { run(bin, 'setup', '-relay', URL_, '-stun', '', '-name', '普通方式'); const h = start(bin, ['run']), l = await until('配对链接', () => h.log.match(/http\S+#p=\S+/)?.[0]); await page.goto('about:blank'); await page.goto(l); await page.getByRole('button', { name: '稍后' }).click(); await page.locator('.pc').filter({ hasText: '普通方式' }).getByRole('button', { name: '连接' }).click({ timeout: 20000 }); await page.getByText('电脑锁屏了').waitFor({ timeout: 40000 }); });
  await browser?.close(); for (const k of kids) k.kill(); rmSync(dir, { recursive: true, force: true, maxRetries: 20, retryDelay: 200 });
}
process.exit(failed ? 1 : 0);

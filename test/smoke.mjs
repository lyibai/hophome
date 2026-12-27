// 在一台真的 Windows、Mac 或 Linux 上试跑：同一台机器上开中继、被远程的程序和浏览器，自己远程自己。
// 用法：node test/smoke.mjs <hophome 程序> [截图目录]，BROWSER 可以是 chromium（默认）、firefox 或 webkit。
// 每一项单独记结果，一项不行也接着试后面的
import { createRequire } from 'node:module';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync, existsSync, mkdirSync, rmSync } from 'node:fs';
import { randomBytes } from 'node:crypto';
import { tmpdir, homedir } from 'node:os';
import { join, resolve } from 'node:path';
import assert from 'node:assert/strict';
const pw = createRequire(import.meta.url)('playwright'), kind = process.env.BROWSER || 'chromium', win = process.platform === 'win32', mac = process.platform === 'darwin';
const bin = resolve(process.argv[2]), shots = process.argv[3], dir = mkdtempSync(join(tmpdir(), 'hop-')), kids = [], sleep = ms => new Promise(r => setTimeout(r, ms)); if (shots) mkdirSync(shots, { recursive: true });
process.env.HOPHOME_LANG = 'zh'; process.env.HOPHOME_DIR = join(dir, 'config');
const start = (cmd, args) => { const p = spawn(cmd, args, { stdio: 'pipe' }); p.log = ''; for (const s of [p.stdout, p.stderr]) s.on('data', b => p.log += b); p.on('error', e => p.log += e); kids.push(p); return p; };
const until = async (what, f, ms = 15000) => { for (const end = Date.now() + ms; Date.now() < end; await sleep(100)) { let v; try { v = await f(); } catch { } if (v) return v; } throw new Error('等不到：' + what); };
const run = (...a) => execFileSync(bin, a, { encoding: 'utf8', timeout: 60000 }), ps = s => execFileSync('powershell', ['-NoProfile', '-Command', s], { encoding: 'utf8' }), js = s => execFileSync('osascript', ['-l', 'JavaScript', '-e', s], { encoding: 'utf8' });
let failed = 0; const item = async (name, f) => { try { const r = await f(); console.log('✓ ' + name + (typeof r === 'string' ? '：' + r : '')); return true; } catch (e) { failed++; console.log('✗ ' + name + '：' + String(e.message).split('\n').slice(0, 6).join(' | ')); return false; } };
const PORT = 18490, URL_ = `http://localhost:${PORT}`; let browser, page, host;
const mouse = () => { if (win) return ps('Add-Type -A System.Windows.Forms; $p=[Windows.Forms.Cursor]::Position; "$($p.X) $($p.Y)"').trim().split(' ').map(Number); if (mac) return js('ObjC.import("AppKit"); const p=$.NSEvent.mouseLocation, h=$.NSScreen.screens.objectAtIndex(0).frame.size.height; Math.round(p.x)+" "+Math.round(h-p.y)').trim().split(' ').map(Number); return execFileSync('xdotool', ['getmouselocation'], { encoding: 'utf8' }).match(/x:(\d+) y:(\d+)/).slice(1).map(Number); };
const prompt = () => win ? start('powershell', ['-NoProfile', '-Command', 'Add-Type -A Microsoft.VisualBasic; "GOT:" + [Microsoft.VisualBasic.Interaction]::InputBox("HopHome","HopHome","")']) : mac ? start('osascript', ['-e', 'tell application "System Events" to activate', '-e', 'tell application "System Events" to set r to text returned of (display dialog "HopHome" default answer "")', '-e', '"GOT:" & r']) : start('xterm', ['-geometry', '200x60+0+0', '-e', `read x; echo "GOT:$x" > ${dir}/typed`]);
const copy = s => win ? ps(`Set-Clipboard -Value '${s}'`) : mac ? execFileSync('pbcopy', { input: s }) : execFileSync('sh', ['-c', `printf '${s}' | xclip -selection clipboard`], { stdio: 'ignore' }), paste = () => (win ? ps('Get-Clipboard') : mac ? execFileSync('pbpaste', { encoding: 'utf8' }) : execFileSync('xclip', ['-selection', 'clipboard', '-o'], { encoding: 'utf8' })).trim();
const card = () => page.locator('.pc').first(), shot = n => shots && page.screenshot({ path: join(shots, `${kind}-${n}.png`) }).catch(() => { });
const open = async () => { await card().getByRole('button', { name: '连接' }).click(); await page.waitForFunction(() => hop.info.w > 0 && document.getElementById('state').hidden, null, { timeout: 40000 }); };
const close = () => page.getByRole('button', { name: '断开' }).click();
/* 画面不能是一整块同样的颜色 */
const varied = () => page.evaluate(() => { const c = document.getElementById('cv'), d = c.getContext('2d').getImageData(0, 0, c.width, c.height).data, s = new Set(); for (let i = 0; i < d.length; i += 4 * 997) s.add(d[i] >> 3 << 10 | d[i + 1] >> 3 << 5 | d[i + 2] >> 3); return s.size > 1; });
try {
  console.log(`系统 ${process.platform} ${process.arch}，浏览器 ${kind}`); const relay = start(bin, ['relay', '-listen', `127.0.0.1:${PORT}`, '-stun', '', '-certs', join(dir, 'relay')]); await until('中继', async () => (await fetch(URL_ + '/v1/status')).ok);
  await item('设置', () => { run('setup', '-relay', URL_, '-stun', 'stun:127.0.0.1:9', '-name', '试跑'); });
  host = start(bin, ['run']); const link = await until('配对链接', () => host.log.match(/http\S+#p=\S+/)?.[0]); await until('挂号', () => host.log.includes('已连上中继'));
  browser = await pw[kind].launch(kind === 'chromium' ? { args: ['--disable-features=WebRtcHideLocalIpsWithMdns'] } : {}); const ctx = await browser.newContext({ locale: 'zh-CN', viewport: { width: 1280, height: 800 }, ...(kind === 'chromium' ? { permissions: ['clipboard-read', 'clipboard-write'] } : {}) }); page = await ctx.newPage(); const errs = []; page.on('pageerror', e => errs.push(e.message));
  if (await item('配对', async () => { await page.goto(link); await page.getByRole('button', { name: '稍后' }).click({ timeout: 20000 }); })) {
    if (await item('打开画面', async () => { await open(); await until('画面有内容', varied); return page.evaluate(() => `${hop.info.name} ${hop.info.w}×${hop.info.h}`); })) {
      await item('直连', async () => { await until('直连', () => page.evaluate(() => hop.s?.cur?.kind === 'direct'), 25000); });
      const to = (x, y) => page.evaluate(([x, y]) => { const r = document.getElementById('cv').getBoundingClientRect(); return [r.left + x / hop.info.w * r.width, r.top + y / hop.info.h * r.height]; }, [x, y]), W = await page.evaluate(() => [hop.info.w, hop.info.h]);
      await item('鼠标', async () => { const w = [Math.round(W[0] / 3), Math.round(W[1] / 3)], p = await to(...w); await page.mouse.move(...p); let m; try { await until('位置', () => { m = mouse(); const k = mac ? [1, 2] : [1]; return k.some(k => Math.abs(m[0] * k - w[0]) < 5 && Math.abs(m[1] * k - w[1]) < 5); }, 8000); } catch { throw new Error(`应该在 ${w}，实际在 ${m}`); } });
      await item('键盘', async () => { const p = prompt(); await sleep(4000); await shot('prompt'); await page.locator('#ime').focus(); await page.keyboard.type('hello hophome 42'); await page.keyboard.press('Enter'); try { await until('输入的内容', () => (win || mac ? p.log : readFileSync(join(dir, 'typed'), 'utf8')).includes('hello hophome 42'), 12000); } catch (e) { throw new Error(e.message + '，收到 ' + JSON.stringify(p.log)); } finally { p.kill(); } });
      if (kind === 'chromium') await item('剪贴板，从电脑到浏览器', async () => { copy('from-host'); await until('内容', () => page.evaluate(async () => await navigator.clipboard.readText() === 'from-host')); });
      await item('剪贴板，从浏览器到电脑', async () => { await page.evaluate(() => { const e = new Event('paste', { cancelable: true }); e.clipboardData = { getData: () => 'from-browser' }; dispatchEvent(e); }); await until('内容', () => paste() === 'from-browser'); });
      await item('声音', async () => { await page.locator('#snd').click(); let t = ''; for (let i = 0; i < 40 && !t.includes('没有声音'); i++) { await sleep(100); t = await page.locator('#toast').textContent(); } if (t.includes('没有声音')) return '这台机器' + t; const m = await page.evaluate(() => ({ got: hop.snd.got, on: hop.snd.on })); assert(m.on, t); return '已打开，收到 ' + m.got + ' 段'; });
      await shot('desktop');
    }
    if (await page.locator('#view').isVisible()) { await shot('view'); await page.evaluate(() => document.getElementById('bye').click()); }
    await item('终端', async () => { await card().getByRole('button', { name: '终端' }).click(); await page.locator('.xterm-screen').waitFor(); const t = () => page.locator('.xterm-rows').innerText(); await until('提示符', async () => (await t()).trim().length > 1, 20000); await sleep(1000); await page.keyboard.type(win ? 'echo "x$(6*7)y"' : 'echo x$((6*7))y'); await page.keyboard.press('Enter'); try { await until('输出', async () => (await t()).includes('x42y')); } catch (e) { throw new Error(e.message + '，屏幕上是 ' + JSON.stringify((await t()).trim())); } finally { await shot('term'); await page.getByRole('button', { name: '关闭' }).click(); } });
    await item('文件', async () => {
      const name = `hophome-试跑-${Date.now()}.bin`, data = randomBytes(3 << 20 | 5); await card().getByRole('button', { name: '文件' }).click(); await page.getByRole('button', { name: '个人文件夹' }).click(); await page.getByRole('button', { name: '新建文件夹' }).and(page.locator(':enabled')).waitFor(); const f = join(homedir(), name);
      try { await page.locator('#sbody input[type=file]').setInputFiles({ name, mimeType: 'application/octet-stream', buffer: data }); await page.getByText('已上传').waitFor(); assert(readFileSync(f).equals(data)); const [d] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name, exact: true }).click()]); assert(readFileSync(await d.path()).equals(data)); await shot('files'); } finally { rmSync(f, { force: true }); await page.getByRole('button', { name: '关闭' }).click(); }
    });
    if (kind === 'chromium' && process.env.INSTALL) await item('安装、后台运行、移除', async () => {
      host.kill(); await sleep(1000); const o = run('install'), at = o.match(/程序在：(.+)/)?.[1]?.trim(), log = join(process.env.HOPHOME_DIR, 'hophome.log'); assert(existsSync(at), o); await until('后台挂号', () => readFileSync(log, 'utf8').includes('已连上中继'), 20000); try { await open(); await until('画面有内容', varied); await close(); } catch (e) { throw new Error(e.message + '，记录：' + readFileSync(log, 'utf8').slice(-600)); } finally { run('uninstall'); } assert(!existsSync(at), '没有删掉 ' + at); return at;
    });
  }
  await item('网页没有报错', () => assert.deepEqual(errs, []));
} catch (e) { failed++; console.log('✗ ' + e.message); }
finally { if (failed) { await shot('end'); console.log('--- 状态：' + await page?.evaluate(() => document.getElementById('state').innerText + ' ' + JSON.stringify(hop.info)).catch(String)); for (const k of kids) console.log('---', k.spawnargs.slice(1, 3).join(' ').slice(0, 100), '\n' + k.log.replace(/.*[█▀▄].*\r?\n/g, '').replace(/#p=\S+/g, '#p=…').slice(-2500)); } await browser?.close(); for (const k of kids) k.kill(); }
process.exit(failed ? 1 : 0);

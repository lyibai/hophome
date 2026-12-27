// 检查每一句给人看的中文都有英文。用法：node test/say.mjs
import { readFileSync, readdirSync } from 'node:fs';
import { en } from '../web/en.js';
const han = /[\u4e00-\u9fff]/, miss = new Set(), need = s => { if (han.test(s) && !(s in en) && !s.split('：').every(x => !han.test(x) || x in en)) miss.add(s); };
const code = s => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/(^|\s)\/\/.*$/gm, '');
for (const f of readdirSync('web').filter(f => f.endsWith('.js') && f !== 'en.js' && f !== 'player.js')) for (const m of code(readFileSync('web/' + f, 'utf8')).matchAll(/'((?:[^'\\\n]|\\.)*)'/g)) if (m[1] !== '中文') need(m[1]);
const html = readFileSync('web/index.html', 'utf8'); for (const m of html.matchAll(/>([^<>]+)</g)) need(m[1].trim()); for (const m of html.matchAll(/(?:aria-label|placeholder)="([^"]+)"/g)) need(m[1]);
for (const f of ['files/files.go', 'shell/shell_windows.go', 'platform/platform.go', 'platform/mac_darwin.go', 'platform/stub.go', 'audio/opus.go', 'audio/stub.go', 'audio/dev_linux.go', 'audio/dev_windows.go']) for (const m of code(readFileSync('internal/' + f, 'utf8')).matchAll(/"((?:[^"\\\n]|\\.)*)"/g)) need(m[1]);
for (const s of miss) console.log(JSON.stringify(s)); if (miss.size) process.exit(1); console.log('✓ 界面的每一句都有英文');

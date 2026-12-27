// 网页和电脑必须按同一规则挑中继，否则找不到对方。用法：node test/roster.mjs
import { byRule, open } from '../web/roster.js';
import { execFileSync } from 'node:child_process';
import assert from 'node:assert/strict';
const es = Array.from({ length: 40 }, (_, i) => ({ url: `https://r${i}.example`, owner: 'o' + i % 9 }));
const go = JSON.parse(execFileSync('go', ['test', './internal/roster', '-run', 'TestPrintRule', '-count=1', '-v'], { encoding: 'utf8', env: { ...process.env, PRINT_RULE: '1' } }).match(/RULE(.*)/)[1]);
for (const [box, want] of Object.entries(go)) assert.deepEqual((await byRule(box, es, 4)).map(e => e.url), want); console.log(`✓ 网页和电脑挑中的中继一致（${Object.keys(go).length} 台电脑）`);
/* 命令行签的名单，网页要能核对；改过一个字就不认 */
import { mkdtempSync, writeFileSync } from 'node:fs'; import { tmpdir } from 'node:os';
const d = mkdtempSync(tmpdir() + '/roster-'), run = (...a) => execFileSync('go', ['run', './cmd/hophome', ...a], { encoding: 'utf8', env: { ...process.env, CGO_ENABLED: '0', HOPHOME_LANG: 'zh' } }); writeFileSync(d + '/e.json', JSON.stringify(es));
const pub = run('list', 'keygen', '-out', d + '/k').trim().split('：').pop(), text = run('list', 'sign', '-key', d + '/k', d + '/e.json'), std = pub.replace(/-/g, '+').replace(/_/g, '/');
assert.equal((await open(std, text)).relays.length, 40); const x = JSON.parse(text); x.list = (x.list[40] === 'A' ? 'B' : 'A') + x.list.slice(1); await assert.rejects(open(std, JSON.stringify(x))); console.log('✓ 网页认得签名的名单，改过的不认');

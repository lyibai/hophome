// 传文件的界面，和 internal/files 对应
import { tr, line, zh } from './say.js';
const enc = new TextEncoder(), dec = new TextDecoder(), HEAD = 13, BLOCK = 256 << 10, WINDOW = 8 << 20;
export const LOST = new Error('连接断开了'); /* 断线了：传到一半的等接上再继续，别的操作直接失败 */
const hex = () => [...crypto.getRandomValues(new Uint8Array(16))].map(x => x.toString(16).padStart(2, '0')).join('');
const el = (tag, props = {}, ...kids) => { const n = Object.assign(document.createElement(tag), props); n.append(...kids); return n; };
const size = n => { if (n < 1000) return n + ' B'; let i = -1; do { n /= 1000; i++; } while (n >= 999.5 && i < 3); return n.toFixed(n < 10 ? 1 : 0) + ' ' + ['kB', 'MB', 'GB', 'TB'][i]; };
const when = t => new Date(t).toLocaleString(zh ? 'zh-CN' : 'en-AU', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });

export class Files {
  constructor(root, s) {
    this.ids = 0; this.waits = []; this.jobs = new Map(); this.path = ''; this.sep = '/';
    this.use(s);
    this.where = el('b', { className: 'where' }); this.up = el('button', { textContent: tr('上一级'), onclick: () => this.go(this.parent) }); this.box = el('div', { className: 'items' }); this.work = el('div', { className: 'work' }); this.note = el('p', { className: 'fnote' });
    const pick = el('input', { type: 'file', multiple: true, hidden: true, onchange: () => { this.send([...pick.files].map(f => ({ f, rel: f.name }))); pick.value = ''; } });
    const pickDir = el('input', { type: 'file', multiple: true, webkitdirectory: true, hidden: true, onchange: () => { this.send([...pickDir.files].map(f => ({ f, rel: f.webkitRelativePath }))); pickDir.value = ''; } });
    this.putDir = el('button', { textContent: tr('上传文件夹'), hidden: !('webkitdirectory' in pickDir), onclick: () => pickDir.click() });
    this.put = el('button', { textContent: tr('上传到这里'), className: 'pri', onclick: () => pick.click() }); this.mk = el('button', { textContent: tr('新建文件夹'), onclick: () => this.edit(null) });
    root.replaceChildren(el('div', { className: 'ftop' }, this.up, this.where, el('button', { textContent: tr('刷新'), onclick: () => this.go(this.path) }), this.mk, this.putDir, this.put, pick, pickDir), this.note, this.work, this.box);
    root.ondragover = e => e.preventDefault(); root.ondrop = e => { e.preventDefault(); if (this.path) dropped(e.dataTransfer).then(l => this.send(l)); }; this.go('');
  }
  use(s) { this.s = s; s.onmessage = b => this.got(b); s.send1 = m => s.send(new Uint8Array([2, ...enc.encode(JSON.stringify(m))])); }
  /* 断线和接上。lost 以后，正在传的等 resume；等不到就 give */
  lost() { this.off = true; for (const j of [...this.jobs.values()]) j.no(LOST); if (this.moving) this.say(tr('连接断开了，接上以后会继续传')); }
  resume(s) { this.off = false; this.use(s); if (this.moving) this.say(''); this.waits.splice(0).forEach(w => w.ok()); if (!this.path && !this.box.childElementCount) this.go(''); }
  bye() { if (!this.off) for (const id of this.jobs.keys()) this.s.send1({ t: 'stop', id }); } /* 自己关掉的，不留半截文件 */
  give(e) { this.waits.splice(0).forEach(w => w.no(e)); }
  back() { return this.off ? new Promise((ok, no) => this.waits.push({ ok, no })) : Promise.resolve(); }
  /* 传一个文件，断了就等接上再来一次。once 发一次请求；j 上记着能不能取消 */
  async hold(once, j) {
    this.moving = (this.moving || 0) + 1; const quit = new Promise((_, no) => { j.stop = () => { if (j.id) this.s.send1({ t: 'stop', id: j.id }); this.jobs.get(j.id)?.no(new Error(tr('已取消'))); no(new Error(tr('已取消'))); }; }); quit.catch(() => { });
    try { for (; ;) try { return await Promise.race([once(), quit]); } catch (e) { if (e !== LOST) throw e; j.again = true; await Promise.race([this.back(), quit]); } } finally { this.moving--; }
  }
  /* 从远程画面上拖进来的，传到「下载」 */
  async drop(l) { const m = await this.ask({ t: 'list', path: '' }), i = m.items.find(i => i.n === '下载') || m.items.find(i => i.n === '个人文件夹') || m.items[0]; if (!i) return; await this.go(i.p); await this.send(l); }
  get busy() { return this.moving > 0; }
  ask(m, on = {}, j) { if (this.off) return Promise.reject(LOST); const id = ++this.ids; if (j) j.id = id; return new Promise((ok, no) => { this.jobs.set(id, { ok, no, ...on }); this.s.send1({ ...m, id }); }).finally(() => this.jobs.delete(id)); }
  got(b) {
    if (b[0] === 5) { const v = new DataView(b.buffer, b.byteOffset); this.jobs.get(v.getUint32(1))?.data?.(Number(v.getBigUint64(5)), b.subarray(HEAD)); return; }
    if (b[0] !== 2) return; const m = JSON.parse(dec.decode(b.subarray(1))), j = this.jobs.get(m.id); if (!j) return;
    if (m.t === 'fail') j.no(new Error(line(m.m))); else if (m.t === 'done' || m.t === 'list') j.ok(m); else j[m.t]?.(m);
  }
  say(s, bad) { this.note.textContent = s; this.note.classList.toggle('bad', !!bad); }
  join(n) { return this.path.endsWith(this.sep) ? this.path + n : this.path + this.sep + n; }

  async go(p) {
    this.say(tr('正在打开…')); let m; try { m = await this.ask({ t: 'list', path: p }); } catch (e) { return this.say(e.message, 1); }
    this.path = m.path; this.sep = m.sep; this.parent = m.up || ''; this.names = new Set(m.items.map(i => i.n)); this.say(m.cut ? tr('这里的东西太多，只列出了前面一部分') : m.items.length ? '' : tr('这里是空的')); this.where.textContent = p ? m.path : tr('常用位置'); this.up.disabled = this.put.disabled = this.putDir.disabled = this.mk.disabled = !m.path;
    m.items.sort((a, b) => !!b.d - !!a.d || (p ? a.n.localeCompare(b.n, undefined, { numeric: true }) : 0)); this.box.replaceChildren(...m.items.map(i => this.row(i)));
  }
  row(i) {
    const p = i.p || this.join(i.n), open = el('button', { className: 'name' + (i.d ? ' dir' : ''), textContent: i.p ? tr(i.n) : i.n, title: i.d ? tr('打开') : tr('下载'), onclick: () => i.d ? this.go(p) : this.get(p, i) }), r = el('div', { className: 'item' }, open, el('span', { textContent: i.d ? '' : size(i.s) }), el('span', { textContent: i.p ? '' : when(i.m) }));
    if (i.p) return r;
    r.append(el('div', { className: 'acts' }, ...(i.d ? [el('button', { textContent: tr('下载'), title: tr('打包成 zip 下载'), onclick: () => this.get(p, i) })] : []), el('button', { textContent: tr('改名'), onclick: () => this.edit(i.n, r) }), el('button', { textContent: tr('删除'), onclick: e => { const b = e.target; if (!b.dataset.sure) { b.dataset.sure = 1; b.textContent = tr('确定删除？'); setTimeout(() => { delete b.dataset.sure; b.textContent = tr('删除'); }, 4000); return; } this.act({ t: 'rm', path: p }); } }))); return r;
  }
  async act(m) { try { await this.ask(m); await this.go(this.path); } catch (e) { this.say(e.message, 1); } }
  edit(old, row) {
    const i = el('input', { value: old || '', placeholder: tr('名字') }), f = el('form', { className: 'item', onsubmit: e => { e.preventDefault(); const n = i.value.trim(); if (!n || n === old) return f.replaceWith(...(row ? [row] : [])); if (/[/\\]/.test(n) || n === '.' || n === '..') return this.say(tr('名字里不能有斜杠'), 1); this.act(old ? { t: 'move', path: this.join(old), to: this.join(n) } : { t: 'mkdir', path: this.join(n) }); } }, i, el('button', { textContent: tr('确定'), className: 'pri' }), el('button', { type: 'button', textContent: tr('取消'), onclick: () => f.replaceWith(...(row ? [row] : [])) }));
    if (row) row.replaceWith(f); else this.box.prepend(f); i.focus();
  }
  bar(name, total) { const p = el('progress', { max: total || 1, value: 0 }), t = el('span', { textContent: '0%' }), x = el('button', { textContent: tr('取消') }), r = el('div', { className: 'job' }, el('span', { className: 'jn', textContent: name }), p, t, x); this.work.append(r); return { x, end: () => r.remove(), at: n => { p.value = n; t.textContent = total ? Math.floor(n / total * 100) + '%' : ''; } }; }

  /* 下载：能直接写进硬盘的浏览器边收边写，其他的先放在内存里。文件夹由电脑边打包边传，断了只能重来 */
  async get(path, i) {
    let out = null, parts = []; const name = i.d ? i.n + '.zip' : i.n, big = tr('这个浏览器一次最多下载 1 GB，请换电脑上的 Chrome 或 Edge');
    if ((i.d || i.s > 100e6) && window.showSaveFilePicker) try { out = await (await showSaveFilePicker({ suggestedName: name })).createWritable(); } catch (e) { if (e.name === 'AbortError') return; }
    if (!out && i.s > 1e9) return this.say(big, 1);
    const u = this.bar(name, i.d ? 0 : i.s), j = {}; let n = 0, mod = 0, w = Promise.resolve(), bad = null; u.x.onclick = () => j.stop();
    try {
      const m = await this.hold(() => {
        if (i.d && j.again) throw new Error(tr('打包到一半断线了，请重新下载'));
        return this.ask({ t: 'get', path, at: n, mod }, { get: m => { mod = m.mod; }, data: (off, b) => { if (off !== n) bad = new Error(tr('传输的内容对不上')); n += b.length; u.at(n); if (!out && n > 1e9) { bad = new Error(big); return j.stop(); } if (out) { const c = b.slice(); w = w.then(() => out.write(c)); w.catch(e => { bad = e; }); } else parts.push(b.slice()); } }, j);
      }, j).catch(e => { throw bad || e; });
      await w; if (bad || m.size !== n) throw bad || new Error(tr('传输的内容对不上'));
      if (out) await out.close(); else { const a = el('a', { href: URL.createObjectURL(new Blob(parts)), download: name }); a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000); } this.say(m.skip ? tr('已下载 {0}，有 {1} 个读不了的没有包含', name, m.skip) : tr('已下载 {0}', name), !!m.skip);
    } catch (e) { out?.abort().catch(() => { }); this.say(name + ': ' + line(e.message), 1); } finally { u.end(); }
  }
  /* 上传。l 里每一项是 { f, rel }，rel 里可以带文件夹 */
  async send(l) {
    const dir = this.path, at = p => dir.endsWith(this.sep) ? dir + p : dir + this.sep + p, fix = p => p.split('/').join(this.sep); if (!dir || !l.length) return;
    const over = new Set(), skip = new Set(), bad = []; let good = 0;
    for (const n of new Set(l.map(x => x.rel.split('/')[0]))) if (this.names.has(n)) (await this.sure(l.some(x => x.rel.startsWith(n + '/')) ? tr('已经有文件夹「{0}」。要合并进去，并换掉同名的文件吗？', n) : tr('已经有「{0}」了，要换成新的吗？', n)) ? over : skip).add(n);
    l = l.filter(x => !skip.has(x.rel.split('/')[0])); if (!l.length) return;
    try { for (const d of new Set(l.map(x => x.rel.split('/').slice(0, -1).join('/')).filter(Boolean))) await this.hold(() => this.ask({ t: 'mkdir', path: at(fix(d)), all: true }), {}); } catch (e) { return this.say(line(e.message), 1); }
    const all = l.length, q = [...l], one = async () => { for (let x; (x = q.shift());) try { if (await this.up1(x.f, at(fix(x.rel)), (all > 1 ? `${all - q.length}/${all} ` : '') + x.rel, over.has(x.rel.split('/')[0]))) good++; } catch (e) { bad.push(x.rel + ': ' + line(e.message)); } };
    await Promise.all(Array.from({ length: Math.min(3, all) }, one)); /* 小文件多的时候，几个一起传能省掉很多来回 */
    const t = bad.length ? (all > 1 ? tr('传好 {0} 个，{1} 个没有成功。', good, bad.length) + ' ' : '') + bad[0] : all > 1 ? tr('已上传 {0} 个文件', good) : tr('已上传 {0}', l[0].rel);
    if (this.path === dir && !this.off) await this.go(dir); this.say(t, bad.length);
  }
  async up1(f, path, name, over) {
    const u = this.bar(name, f.size), key = hex(), j = {}; let all = f.size === 0; u.x.onclick = () => j.stop();
    try {
      await this.hold(async () => {
        if (j.again && all && !over) { const cut = path.lastIndexOf(this.sep), m = await this.ask({ t: 'list', path: path.slice(0, cut) || this.sep }); if (m.items.some(i => i.n === path.slice(cut + 1) && i.s === f.size)) return; } /* 其实已经传完，只是没听到回话 */
        let done = 0, dead = false, wake = () => { }; const s = this.s, job = this.ask({ t: 'put', path, size: f.size, over, key }, { at: m => { done = m.n; u.at(done); wake(); }, go: async m => {
          const id = j.id; done = m.at || 0; u.at(done);
          try { for (let o = done; o < f.size && !dead; o += BLOCK) { while (o - done > WINDOW && !dead) await new Promise(r => { wake = r; setTimeout(r, 1000); }); const d = new Uint8Array(await f.slice(o, o + BLOCK).arrayBuffer()), b = new Uint8Array(HEAD + d.length), v = new DataView(b.buffer); b[0] = 5; v.setUint32(1, id); v.setBigUint64(5, BigInt(o)); b.set(d, HEAD); if (dead || s.dead) return; s.send(b); if (o + BLOCK >= f.size) all = true; } } catch { s.send1({ t: 'stop', id }); this.jobs.get(id)?.no(new Error(tr('读不了这个文件'))); }
        } }, j);
        try { await job; } finally { dead = true; wake(); }
      }, j); return true;
    } finally { u.end(); }
  }
  sure(q) { return new Promise(ok => { const end = v => { r.remove(); ok(v); }, r = el('div', { className: 'job' }, el('span', { className: 'jn', textContent: q }), el('button', { textContent: tr('换掉'), onclick: () => end(true) }), el('button', { textContent: tr('跳过'), className: 'pri', onclick: () => end(false) })); this.work.append(r); }); }
}
/* 拖进来的东西，文件夹也展开。要在事件里马上调用，过后就读不到了 */
export async function dropped(t) {
  const es = [...t.items || []].map(i => i.webkitGetAsEntry?.()).filter(Boolean), l = []; if (!es.length) return [...t.files].map(f => ({ f, rel: f.name }));
  const walk = async (e, at) => { if (e.isFile) return l.push({ f: await new Promise((ok, no) => e.file(ok, no)), rel: at + e.name }); const r = e.createReader(); for (; ;) { const some = await new Promise((ok, no) => r.readEntries(ok, no)); if (!some.length) return; for (const x of some) await walk(x, at + e.name + '/'); } };
  for (const e of es) await walk(e, ''); return l;
}

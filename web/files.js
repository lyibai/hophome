// 传文件的界面，和 internal/files 对应
import { tr, line, zh } from './say.js';
const enc = new TextEncoder(), dec = new TextDecoder(), HEAD = 13, BLOCK = 256 << 10, WINDOW = 8 << 20;
const el = (tag, props = {}, ...kids) => { const n = Object.assign(document.createElement(tag), props); n.append(...kids); return n; };
const size = n => { if (n < 1000) return n + ' B'; let i = -1; do { n /= 1000; i++; } while (n >= 999.5 && i < 3); return n.toFixed(n < 10 ? 1 : 0) + ' ' + ['kB', 'MB', 'GB', 'TB'][i]; };
const when = t => new Date(t).toLocaleString(zh ? 'zh-CN' : 'en-AU', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });

export class Files {
  constructor(root, s) {
    this.s = s; this.ids = 0; this.jobs = new Map(); this.path = ''; this.sep = '/';
    s.onmessage = b => this.got(b); s.send1 = m => s.send(new Uint8Array([2, ...enc.encode(JSON.stringify(m))]));
    this.where = el('b', { className: 'where' }); this.up = el('button', { textContent: tr('上一级'), onclick: () => this.go(this.parent) }); this.box = el('div', { className: 'items' }); this.work = el('div', { className: 'work' }); this.note = el('p', { className: 'fnote' });
    const pick = el('input', { type: 'file', multiple: true, hidden: true, onchange: () => { this.send([...pick.files]); pick.value = ''; } });
    this.put = el('button', { textContent: tr('上传到这里'), className: 'pri', onclick: () => pick.click() }); this.mk = el('button', { textContent: tr('新建文件夹'), onclick: () => this.edit(null) });
    root.replaceChildren(el('div', { className: 'ftop' }, this.up, this.where, el('button', { textContent: tr('刷新'), onclick: () => this.go(this.path) }), this.mk, this.put, pick), this.note, this.work, this.box);
    root.ondragover = e => e.preventDefault(); root.ondrop = e => { e.preventDefault(); if (this.path) this.send([...e.dataTransfer.files]); }; this.go('');
  }
  get busy() { return [...this.jobs.values()].some(j => j.moving); }
  ask(m, on = {}) { const id = ++this.ids; return new Promise((ok, no) => { this.jobs.set(id, { ok, no, ...on }); this.s.send1({ ...m, id }); }).finally(() => this.jobs.delete(id)); }
  got(b) {
    if (b[0] === 5) { const v = new DataView(b.buffer, b.byteOffset); this.jobs.get(v.getUint32(1))?.data?.(Number(v.getBigUint64(5)), b.subarray(HEAD)); return; }
    if (b[0] !== 2) return; const m = JSON.parse(dec.decode(b.subarray(1))), j = this.jobs.get(m.id); if (!j) return;
    if (m.t === 'fail') j.no(new Error(line(m.m))); else if (m.t === 'done' || m.t === 'list') j.ok(m); else j[m.t]?.(m);
  }
  say(s, bad) { this.note.textContent = s; this.note.classList.toggle('bad', !!bad); }
  join(n) { return this.path.endsWith(this.sep) ? this.path + n : this.path + this.sep + n; }

  async go(p) {
    this.say(tr('正在打开…')); let m; try { m = await this.ask({ t: 'list', path: p }); } catch (e) { return this.say(e.message, 1); }
    this.path = m.path; this.sep = m.sep; this.parent = m.up || ''; this.names = new Set(m.items.map(i => i.n)); this.say(m.cut ? tr('这里的东西太多，只列出了前面一部分') : m.items.length ? '' : tr('这里是空的')); this.where.textContent = p ? m.path : tr('常用位置'); this.up.disabled = this.put.disabled = this.mk.disabled = !m.path;
    m.items.sort((a, b) => !!b.d - !!a.d || (p ? a.n.localeCompare(b.n, undefined, { numeric: true }) : 0)); this.box.replaceChildren(...m.items.map(i => this.row(i)));
  }
  row(i) {
    const p = i.p || this.join(i.n), open = el('button', { className: 'name' + (i.d ? ' dir' : ''), textContent: i.p ? tr(i.n) : i.n, title: i.d ? tr('打开') : tr('下载'), onclick: () => i.d ? this.go(p) : this.get(p, i) }), r = el('div', { className: 'item' }, open, el('span', { textContent: i.d ? '' : size(i.s) }), el('span', { textContent: i.p ? '' : when(i.m) }));
    if (i.p) return r;
    r.append(el('button', { textContent: tr('改名'), onclick: () => this.edit(i.n, r) }), el('button', { textContent: tr('删除'), onclick: e => { const b = e.target; if (!b.dataset.sure) { b.dataset.sure = 1; b.textContent = tr('确定删除？'); setTimeout(() => { delete b.dataset.sure; b.textContent = tr('删除'); }, 4000); return; } this.act({ t: 'rm', path: p }); } })); return r;
  }
  async act(m) { try { await this.ask(m); await this.go(this.path); } catch (e) { this.say(e.message, 1); } }
  edit(old, row) {
    const i = el('input', { value: old || '', placeholder: tr('名字') }), f = el('form', { className: 'item', onsubmit: e => { e.preventDefault(); const n = i.value.trim(); if (!n || n === old) return f.replaceWith(...(row ? [row] : [])); if (/[/\\]/.test(n) || n === '.' || n === '..') return this.say(tr('名字里不能有斜杠'), 1); this.act(old ? { t: 'move', path: this.join(old), to: this.join(n) } : { t: 'mkdir', path: this.join(n) }); } }, i, el('button', { textContent: tr('确定'), className: 'pri' }), el('button', { type: 'button', textContent: tr('取消'), onclick: () => f.replaceWith(...(row ? [row] : [])) }));
    if (row) row.replaceWith(f); else this.box.prepend(f); i.focus();
  }
  bar(name, total) { const p = el('progress', { max: total || 1, value: 0 }), t = el('span', { textContent: '0%' }), x = el('button', { textContent: tr('取消') }), r = el('div', { className: 'job' }, el('span', { className: 'jn', textContent: name }), p, t, x); this.work.append(r); return { x, end: () => r.remove(), at: n => { p.value = n; t.textContent = total ? Math.floor(n / total * 100) + '%' : ''; } }; }

  /* 下载：能直接写进硬盘的浏览器边收边写，其他的先放在内存里 */
  async get(path, i) {
    let out = null; const parts = [];
    if (i.s > 100e6 && window.showSaveFilePicker) try { out = await (await showSaveFilePicker({ suggestedName: i.n })).createWritable(); } catch (e) { if (e.name === 'AbortError') return; }
    if (!out && i.s > 1e9) return this.say(tr('这个浏览器一次最多下载 1 GB，请换电脑上的 Chrome 或 Edge'), 1);
    const u = this.bar(i.n, i.s), id = this.ids + 1; let n = 0, w = Promise.resolve(), bad = null; u.x.onclick = () => { this.s.send1({ t: 'stop', id }); this.jobs.get(id)?.no(new Error(tr('已取消'))); };
    try {
      const m = await this.ask({ t: 'get', path }, { moving: true, data: (off, b) => { if (off !== n) bad = new Error(tr('传输的内容对不上')); n += b.length; u.at(n); if (out) { const c = b.slice(); w = w.then(() => out.write(c)); w.catch(e => { bad = e; }); } else parts.push(b.slice()); } });
      await w; if (bad || m.size !== n) throw bad || new Error(tr('传输的内容对不上'));
      if (out) await out.close(); else { const a = el('a', { href: URL.createObjectURL(new Blob(parts)), download: i.n }); a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 60000); } this.say(tr('已下载 {0}', i.n));
    } catch (e) { out?.abort().catch(() => { }); this.say(i.n + ': ' + e.message, 1); } finally { u.end(); }
  }
  async send(fs) {
    const dir = this.path; if (!dir) return;
    for (const f of fs) {
      let over = false; if (this.names.has(f.name)) { over = await this.sure(tr('已经有「{0}」了，要换成新的吗？', f.name)); if (!over) continue; }
      const u = this.bar(f.name, f.size), id = this.ids + 1; let done = 0, dead = null, wake = () => { };
      const job = this.ask({ t: 'put', path: this.join(f.name), size: f.size, over }, { moving: true, at: m => { done = m.n; u.at(done); wake(); }, go: async () => {
        try { for (let o = 0; o < f.size && !dead; o += BLOCK) { while (o - done > WINDOW && !dead) await new Promise(r => { wake = r; setTimeout(r, 1000); }); const d = new Uint8Array(await f.slice(o, o + BLOCK).arrayBuffer()), b = new Uint8Array(HEAD + d.length), v = new DataView(b.buffer); b[0] = 5; v.setUint32(1, id); v.setBigUint64(5, BigInt(o)); b.set(d, HEAD); if (dead || this.s.dead) return; this.s.send(b); } } catch { this.s.send1({ t: 'stop', id }); this.jobs.get(id)?.no(new Error(tr('读不了这个文件'))); }
      } });
      u.x.onclick = () => { this.s.send1({ t: 'stop', id }); this.jobs.get(id)?.no(new Error(tr('已取消'))); };
      try { await job; this.say(tr('已上传 {0}', f.name)); } catch (e) { dead = e; wake(); this.say(f.name + ': ' + e.message, 1); } finally { u.end(); }
    }
    if (this.path === dir) { const t = this.note.textContent, bad = this.note.classList.contains('bad'); await this.go(dir); if (t) this.say(t, bad); }
  }
  sure(q) { return new Promise(ok => { const end = v => { r.remove(); ok(v); }, r = el('div', { className: 'job' }, el('span', { className: 'jn', textContent: q }), el('button', { textContent: tr('换掉'), onclick: () => end(true) }), el('button', { textContent: tr('跳过'), className: 'pri', onclick: () => end(false) })); this.work.append(r); }); }
}

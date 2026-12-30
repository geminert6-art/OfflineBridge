import {decorateExactPath,exactPathAria} from './pathDisplay.mjs';
// Paged manifest viewer. Every offered path is inspectable, including beyond
// the first page. Details use textContent for untrusted names and exact hashes.
import { array, bytes, plural } from './ui.mjs';
const el = (tag, cl = '', txt = '') => {
  const x = document.createElement(tag);
  if (cl) x.className = cl;
  if (txt) x.textContent = txt;
  return x;
};
export function mountFiles(
  host,
  files,
  progress = {},
  {
    onRemove,
    onError,
    removeLabel = 'Remove from selection',
    removeAria = (f) => 'Remove ' + (f.path || f.name) + ' from selection',
    label = 'Offered files',
    searchable = true,
  } = {},
) {
  if (!host) return;
  const all = [...array(files)],
    size = 18;
  let page = 0,
    query = '';
  const wrap = el('section', 'manifest-view');
  wrap.setAttribute('aria-label', label);
  let search;
  if (searchable && all.length > 8) {
    const label = el('label', 'field', 'Find a file');
    search = el('input');
    search.type = 'search';
    search.placeholder = 'Filter paths';
    search.autocomplete = 'off';
    label.append(search);
    wrap.append(label);
  }
  const stats = el('p', 'micro manifest-count');
  stats.setAttribute('aria-live', 'polite');
  wrap.append(stats);
  const rows = el('div', 'manifest-list');
  rows.dataset.scrollRegion=label;
  const nav = el('div', 'spread manifest-nav');
  const prev = el('button', 'btn text compact', 'Previous');
  const next = el('button', 'btn text compact', 'Next');
  prev.type = next.type = 'button';
  const index = el('span', 'micro');
  nav.append(prev, index, next);
  wrap.append(rows, nav);
  host.replaceChildren(wrap);
  const visible = new Map();
  function writeFacts(dl, f, p = {}) {
    const facts = [];
    if (f.sha256) facts.push(['SHA-256', f.sha256, 'hash']);
    if (p.publishedPath) facts.push(['Saved as',p.publishedPath,'exact-path']);
    if (typeof p.done === 'boolean')
      facts.push(['Verification', p.done ? 'Verified and published' : 'Not yet published']);
    if (!p.done && Number.isSafeInteger(p.offset) && p.offset > 0)
      facts.push(['Committed bytes', bytes(p.offset)]);
    if (!facts.length) facts.push(['Relative path',f.path||f.name,'exact-path']);
    const key = JSON.stringify(facts);
    if (dl.dataset.key === key) return;
    dl.dataset.key = key;
    dl.replaceChildren();
    for(const [term,desc,klass] of facts){const dd=el('dd',klass||'',String(desc));if(klass==='exact-path')decorateExactPath(dd,desc);dl.append(el('dt','',term),dd);}
  }
  function draw() {
    const found = query
      ? all.filter((f) =>
          String(f.path || f.name || '')
            .toLocaleLowerCase()
            .includes(query),
        )
      : all;
    const pages = Math.max(1, Math.ceil(found.length / size));
    page = Math.min(Math.max(0, page), pages - 1);
    stats.textContent = query
      ? plural(found.length, 'matching file') + ' of ' + all.length
      : plural(all.length, 'file') + ' · expand a row for details';
    rows.replaceChildren();
    visible.clear();
    for (const f of found.slice(page * size, (page + 1) * size)) {
      const path = f.path || f.name || 'Unnamed file',
        p = progress?.[path] || {};
      const item = el('details', 'manifest-file');
      const summary = el('summary');
      const n=decorateExactPath(el('span','manifest-name'),path);
      const sz=el('span','micro mono',bytes(f.size));
      summary.setAttribute('aria-label',exactPathAria('File: ',path)+' — '+bytes(f.size));
      summary.append(n,sz);
      item.append(summary);
      const dl = el('dl', 'file-meta');
      writeFacts(dl, f, p);
      visible.set(path, { dl, f });
      item.append(dl);
      if (typeof onRemove === 'function') {
        const remove = el('button', 'btn text compact', removeLabel);
        remove.type = 'button';
        remove.setAttribute('aria-label', removeAria(f));
        remove.addEventListener('click', async () => {
          remove.disabled = true;
          try {
            if ((await onRemove(f)) === false) {
              remove.disabled = false;
              return;
            }
          } catch (e) {
            remove.disabled = false;
            onError?.(e);
            return;
          }
          const i = all.indexOf(f);
          if (i !== -1) all.splice(i, 1);
          draw();
          (
            rows.querySelector('summary') ||
            search ||
            host.closest('dialog')?.querySelector('[data-action=close]')
          )?.focus();
        });
        item.append(remove);
      }
      rows.append(item);
    }
    if (!found.length)
      rows.append(
        el('p', 'empty-copy', query ? 'No file paths match.' : 'No files in this entry.'),
      );
    nav.hidden = pages <= 1;
    index.textContent = page + 1 + ' of ' + pages;
    prev.disabled = page === 0;
    next.disabled = page + 1 >= pages;
  }
  if (search)
    search.addEventListener('input', () => {
      query = search.value.trim().toLocaleLowerCase();
      page = 0;
      draw();
    });
  prev.addEventListener('click', () => {
    page--;
    draw();
  });
  next.addEventListener('click', () => {
    page++;
    draw();
  });
  draw();
  return {
    updateProgress(next) {
      progress = next && typeof next === 'object' ? next : {};
      for (const [path, { dl, f }] of visible) writeFacts(dl, f, progress[path]);
    },
  };
}

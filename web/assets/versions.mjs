import {decorateExactPath,exactPathAria} from './pathDisplay.mjs';
// Bounded local-only version inventory. Cancels an outstanding lookup when a
// dialog closes or a newer query supersedes it. Never reads user document bytes.
import { array, bytes, plural, when } from './ui.mjs';
const elem = (tag, cls = '', txt = '') => {
  const el = document.createElement(tag);
  if (cls) el.className = cls;
  if (txt) el.textContent = txt;
  return el;
};
export function mountVersionInventory(host,load,onPick,onError,{local=false}={}) {
  if (!host) return () => {};
  let request = null,
    closed = false,
    debounce = 0,
    after = '',
    back = [],
    next = '';
  const section = elem('section', 'version-inventory');
  section.setAttribute('aria-label', 'Browse retained versions');
  const title = elem('h3', '', 'Browse retained paths');
  const helper = elem(
    'p',
    'micro',
    local?'Local recovery records from this selected folder. No file contents or names are sent to the peer.':'Local recovery records from this linked folder. No file contents or names are sent to the peer.',
  );
  const label = elem('label', 'field', 'Find a retained path'),
    input = elem('input');
  input.type = 'search';
  input.maxLength = 180;
  input.autocomplete = 'off';
  input.placeholder = 'Filter relative paths';
  label.append(input);
  const live = elem('p', 'micro');
  live.setAttribute('aria-live', 'polite');
  const results = elem('div', 'retained-paths');
  results.dataset.scrollRegion='Retained file paths';
  const controls = elem('div', 'actions');
  const prev = elem('button', 'btn text compact', 'Previous paths'),
    forward = elem('button', 'btn text compact', 'Next paths'),
    refresh = elem('button', 'btn text compact', 'Refresh paths');
  for (const b of [prev, forward, refresh]) b.type = 'button';
  controls.append(prev, forward, refresh);
  section.append(title, helper, label, live, results, controls);
  host.replaceChildren(section);
  const draw = async () => {
    request?.abort();
    const ctl = new AbortController();
    request = ctl;
    live.textContent = 'Checking local recovery records…';
    prev.disabled = true;
    forward.disabled = true;
    refresh.disabled = true;
    try {
      const q = await load({ query: input.value.trim(), after, limit: 20 }, ctl.signal);
      if (closed || request !== ctl) return;
      if (!Array.isArray(q.paths)) throw Error('Version browsing is unavailable in this service.');
      next = q.more && q.nextAfter && q.nextAfter !== after ? q.nextAfter : '';
      const found = array(q.paths);
      live.textContent =
        plural(Number(q.total) || 0, 'matching path') +
        (q.skipped > 0
          ? ' · ' +
            plural(
              q.skipped,
              'unreadable, unsupported or private entry skipped',
              'unreadable, unsupported or private entries skipped',
            )
          : '');
      const children = found.map((row) => {
        const item = elem('button', 'inventory-path'),
          name=decorateExactPath(elem('span','row-title'),String(row.path));
        item.type = 'button';
        item.setAttribute('aria-label',exactPathAria('Show versions of ',row.path));
        const detail = elem(
          'span',
          'row-desc',
          plural(Number(row.versions) || 0, 'version') +
            ' · ' +
            bytes(row.previousBytes) +
            ' of previous content' +
            (when(row.newest) ? ' · ' + when(row.newest) : ''),
        );
        item.append(name, detail);
        if (row.unsettled > 0)
          item.append(elem('span', 'micro', plural(row.unsettled, 'interrupted record')));
        item.addEventListener('click', async () => {
          item.disabled = true;
          try {
            await onPick(row.path);
          } catch (e) {
            onError?.(e);
            if (item.isConnected) item.disabled = false;
          }
        });
        return item;
      });
      if (!found.length)
        children.push(
          elem(
            'p',
            'empty-copy',
            input.value
              ? 'No retained paths match this search.'
              : 'No retained versions found in this folder.',
          ),
        );
      results.replaceChildren(...children);
    } catch (e) {
      if (closed || request !== ctl || e.name === 'AbortError') return;
      live.textContent =
        'Could not list retained records: ' + e.message + ' You can enter an exact path below.';
      results.replaceChildren();
      next = '';
    } finally {
      if (!closed && request === ctl) {
        prev.disabled = !back.length;
        forward.disabled = !next;
        refresh.disabled = false;
        prev.hidden = !back.length && !next;
        forward.hidden = !back.length && !next;
      }
    }
  };
  input.addEventListener('input', () => {
    clearTimeout(debounce);
    request?.abort();
    next = '';
    after = '';
    back = [];
    debounce = setTimeout(draw, 320);
  });
  prev.addEventListener('click', () => {
    if (back.length) {
      after = back.pop();
      draw();
    }
  });
  forward.addEventListener('click', () => {
    if (next) {
      back.push(after);
      after = next;
      draw();
    }
  });
  refresh.addEventListener('click', draw);
  draw();
  return () => {
    closed = true;
    clearTimeout(debounce);
    request?.abort();
  };
}

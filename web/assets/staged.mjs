// Bounded private-copy inventory, never a source-directory scan. The service
// owns cursor order and can protect staging used by an active/resumable job.
import { array, bytes, plural, total } from './ui.mjs';
import { mountFiles } from './files.mjs';
export function stageStats(state) {
  const files = array(state?.staged);
  return {
    count:
      Number.isSafeInteger(state?.stagedCount) && state.stagedCount >= 0
        ? state.stagedCount
        : files.length,
    size:
      Number.isSafeInteger(state?.stagedBytes) && state.stagedBytes >= 0
        ? state.stagedBytes
        : total(files),
  };
}
const elem = (tag, klass = '', txt = '') => {
  const e = document.createElement(tag);
  e.className = klass;
  e.textContent = txt;
  return e;
};
export function mountStagedPages(host, load, discard, onError, onStart) {
  if (!host) return () => {};
  const root = elem('section', 'manifest-view');
  root.setAttribute('aria-label', 'Browse all private temporary copies');
  const label = elem('label', 'field', 'Find a private copy'),
    input = elem('input');
  input.type = 'search';
  input.maxLength = 180;
  input.placeholder = 'Filter all prepared file paths';
  input.autocomplete = 'off';
  label.append(input);
  root.append(label);
  const status = elem('p', 'micro');
  status.setAttribute('role', 'status');
  const page = elem('div', 'staged-page');
  const nav = elem('div', 'spread manifest-nav');
  const back = elem('button', 'btn secondary compact', 'Previous page'),
    next = elem('button', 'btn secondary compact', 'Next page'),
    refresh = elem('button', 'btn text compact', 'Refresh');
  for (const b of [back, next, refresh]) b.type = 'button';
  nav.append(back, next, refresh);
  root.append(status, page, nav);
  host.replaceChildren(root);
  let disposed = false,
    request = null,
    timer = 0,
    after = '',
    nextAfter = '',
    history = [];
  function reset() {
    clearTimeout(timer);
    request?.abort();
    request = null;
    after = '';
    nextAfter = '';
    history = [];
    back.disabled = next.disabled = true;
  }
  async function draw() {
    if (disposed) return;
    onStart?.();
    request?.abort();
    const ctl = new AbortController();
    request = ctl;
    const timeout = setTimeout(() => ctl.abort(), 8000);
    status.textContent = 'Reading local copies…';
    next.disabled = back.disabled = refresh.disabled = true;
    page.replaceChildren();
    try {
      const response = await load({ query: input.value.trim(), after, limit: 18 }, ctl.signal);
      if (disposed || request !== ctl) return;
      if (
        !Array.isArray(response?.files) ||
        !Number.isSafeInteger(response?.count) ||
        response.count < response.files.length ||
        !Number.isSafeInteger(response?.totalBytes) ||
        response.totalBytes < 0 ||
        response.files.length > 18 ||
        response.files.some((f) => !f.id || typeof f.path !== 'string')
      )
        throw Error('Incomplete private-copy page.');
      const files = response.files;
      nextAfter = response.more && typeof response.nextAfter === 'string' ? response.nextAfter : '';
      status.textContent =
        plural(
          response.count,
          input.value.trim() ? 'matching private copy' : 'private copy',
          input.value.trim() ? 'matching private copies' : 'private copies',
        ) +
        ' · ' +
        bytes(response.totalBytes) +
        (files.length ? ' · showing ' + files.length : '');
      mountFiles(
        page,
        files,
        {},
        {
          label: 'Private temporary copies',
          searchable: false,
          removeLabel: 'Remove temporary copy',
          removeAria: (f) => 'Remove temporary copy of ' + f.path,
          onRemove: async (f) => {
            await discard(f);
            if (!disposed) {
              reset();
              await draw();
              if (!disposed)
                (page.querySelector('summary') || input).focus({ preventScroll: true });
            }
            return false;
          },
          onError: (e) => {
            if (!disposed) onError?.(e);
          },
        },
      );
    } catch (e) {
      if (disposed || request !== ctl) return;
      nextAfter = '';
      status.textContent = 'Could not list private copies. Refresh to try again.';
      onError?.(e);
    } finally {
      clearTimeout(timeout);
      if (!disposed && request === ctl) {
        back.disabled = !history.length;
        next.disabled = !nextAfter;
        refresh.disabled = false;
      }
    }
  }
  input.addEventListener('input', () => {
    reset();
    page.replaceChildren();
    status.textContent = 'Searching local copies…';
    timer = setTimeout(draw, 260);
  });
  back.addEventListener('click', () => {
    if (history.length) {
      after = history.pop();
      draw();
    }
  });
  next.addEventListener('click', () => {
    if (nextAfter) {
      history.push(after);
      after = nextAfter;
      draw();
    }
  });
  refresh.addEventListener('click', () => {
    reset();
    draw();
  });
  draw();
  return () => {
    disposed = true;
    clearTimeout(timer);
    request?.abort();
  };
}

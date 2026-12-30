// Pure display helpers shared by every view; peer/filename strings are untrusted.
export function esc(x) {
  return String(x ?? '').replace(
    /[&<>"']/g,
    (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c],
  );
}
export function array(x) {
  return Array.isArray(x) ? x : [];
}
export function bytes(n) {
  const v = Number(n);
  if (!Number.isFinite(v) || v < 0) return 'Unknown size';
  if (v < 1024) return String(Math.floor(v)) + ' B';
  const u = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
  let q = v / 1024,
    i = 0;
  while (q >= 1024 && i < u.length - 1) {
    q /= 1024;
    i++;
  }
  return Number(q.toFixed(q >= 100 ? 0 : q >= 10 ? 1 : 2)).toLocaleString() + ' ' + u[i];
}
export const total = (fs) => array(fs).reduce((n, f) => n + Math.max(Number(f.size) || 0, 0), 0);
export function shortId(id) {
  const s = String(id || '');
  return s.length > 14 ? s.slice(0, 7) + '…' + s.slice(-6) : s;
}
export function fingerprint(id) {
  return (
    String(id || '')
      .match(/.{1,4}/g)
      ?.join(' ') || 'Not provided'
  );
}
export const plural = (n, one, many = one + 's') => String(n) + ' ' + (n === 1 ? one : many);
const displayWhen = new Intl.DateTimeFormat(undefined, {
  month: 'short',
  day: 'numeric',
  hour: 'numeric',
  minute: '2-digit',
});
export function when(x) {
  if (!x) return '';
  const t = new Date(x);
  if (!Number.isFinite(t.getTime()) || t.getFullYear() < 2000) return '';
  return displayWhen.format(t);
}
export function normalizeState(raw) {
  if (!raw || typeof raw !== 'object' || !raw.self || !raw.self.id)
    throw new Error('The local service returned an incomplete device identity.');
  const groups = Object.fromEntries(
    ['peers', 'nearby', 'pairRequests', 'offers', 'transfers', 'history', 'profiles'].map((k) => [
      k,
      array(raw[k]),
    ]),
  );
  return {
    ...raw,
    ...groups,
    self: raw.self,
    settings: raw.settings || {},
    capabilities: raw.capabilities || {},
  };
}
export function direction(t) {
  return /^(in|receive|received|incoming|download)$/i.test(t.direction || '')
    ? 'incoming'
    : 'outgoing';
}
const statusMap = {
  pending: 'Awaiting approval',
  approved: 'Ready to receive',
  completed: 'Completed',
  complete: 'Completed',
  done: 'Completed',
  succeeded: 'Completed',
  awaiting: 'Awaiting approval',
  waiting: 'Awaiting receiver',
  reconnecting: 'Reconnecting',
  queued: 'Queued',
  staging: 'Preparing files',
  sending: 'Sending',
  receiving: 'Receiving',
  retrying: 'Retrying',
  running: 'In progress',
  paused: 'Paused',
  failed: 'Failed',
  error: 'Failed',
  rejected: 'Declined',
  cancelled: 'Canceled',
  canceled: 'Canceled',
  interrupted: 'Interrupted',
  accepted: 'Accepted',
};
export function statusText(s) {
  const k = String(s || '').toLowerCase();
  return statusMap[k] || String(s || 'Unknown');
}
export const isDone = (s) =>
  ['completed', 'complete', 'done', 'succeeded'].includes(String(s || '').toLowerCase());
export const isClosed = (s) =>
  isDone(s) ||
  ['failed', 'error', 'rejected', 'cancelled', 'canceled'].includes(String(s || '').toLowerCase());
export const isRetryable = (s) =>
  ['paused', 'failed', 'error', 'interrupted', 'retry'].includes(String(s || '').toLowerCase());
export const fileCount = (t) =>
  Number.isSafeInteger(t?.fileCount) && t.fileCount >= 0 ? t.fileCount : array(t?.files).length;
export const transferKey = (t) => direction(t) + ':' + t.id;
export function completeManifest(t) {
  if (!t || !Array.isArray(t.files) || t.manifestTruncated || fileCount(t) !== t.files.length)
    return false;
  return !(
    Number.isSafeInteger(t.totalBytes) &&
    t.totalBytes >= 0 &&
    total(t.files) !== t.totalBytes
  );
}
export function progress(t) {
  const size =
    Number.isSafeInteger(t.totalBytes) && t.totalBytes >= 0
      ? t.totalBytes
      : total(t.files) || Math.max(0, Number(t.size) || 0);
  let done =
    t.doneBytes ?? (typeof t.progress === 'number' ? t.progress : (t.transferred ?? t.bytesDone));
  if (!Number.isFinite(Number(done))) {
    done = Object.values(t.progress || {}).reduce(
      (n, p) => n + Math.max(0, Number(p.offset ?? p.bytes) || 0),
      0,
    );
  }
  done = Math.max(0, Math.min(size, Number(done) || 0));
  return {
    done,
    size,
    percent: size > 0 ? Math.min(100, Math.round((100 * done) / size)) : isDone(t.status) ? 100 : 0,
  };
}
export function activityRows(s) {
  const out = [],
    seen = new Set();
  for (const rec of [
    ...array(s.transfers),
    ...array(s.offers).map((t) => ({ ...t, direction: 'incoming' })),
    ...array(s.history),
  ]) {
    if (!rec?.id) continue;
    const key = direction(rec) + ':' + rec.id;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(rec);
  }
  return out.sort(
    (a, b) =>
      (Date.parse(b.updatedAt || b.createdAt) || 0) - (Date.parse(a.updatedAt || a.createdAt) || 0),
  );
}
export function safeRelPath(p) {
  if (
    typeof p !== 'string' ||
    !p ||
    new TextEncoder().encode(p).length > 1024 ||
    /[\\:\p{Cc}\p{Cf}\p{Cs}\u2028\u2029\ufffd<>|"*?]/u.test(p)
  )
    return false;
  const parts = p.split('/');
  if (parts.length > 32) return false;
  return parts.every((x) => {
    if (
      !x ||
      x === '.' ||
      x === '..' ||
      new TextEncoder().encode(x).length > 240 ||
      /[ .]$/.test(x)
    )
      return false;
    const base = x.split('.', 1)[0].replace(/ +$/, '').toUpperCase();
    if (/^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|CLOCK\$|COM[0-9¹²³]|LPT[0-9¹²³])$/.test(base))
      return false;
    return !/^\.offlinebridge(?:$|[-.])/i.test(x);
  });
}
export function qrPayload(invitation) {
  const s = typeof invitation === 'string' ? invitation : JSON.stringify(invitation);
  // QR encoder byte mode is ISO-8859-1. JSON unicode escapes preserve the identity exactly.
  return s.replace(/[^\x20-\x7e]/g, (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'));
}
export const icoPaths = {
  desk: '<path d="M3 5h18v12H3zM8 21h8m-4-4v4"/><path d="m7 11 3 3 5-6"/>',
  sync: '<path d="M3 7.5A1.5 1.5 0 0 1 4.5 6H9l2 2h8.5A1.5 1.5 0 0 1 21 9.5V17"/><path d="M3 9v8.5A1.5 1.5 0 0 0 4.5 19H11m3-5h6l-2-2m2 6h-6l2 2"/>',
  activity: '<path d="M3 12h4l3-8 4 16 3-8h4"/>',
  sliders:
    '<path d="M3 6h7m4 0h7M3 12h2m4 0h12M3 18h11m4 0h3"/><circle cx="12" cy="6" r="2"/><circle cx="7" cy="12" r="2"/><circle cx="16" cy="18" r="2"/>',
  lock: '<rect x="5.5" y="10.5" width="13" height="10" rx="2"/><path d="M8 10V7.5a4 4 0 0 1 8 0V10m-4 4v3"/>',
  link: '<path d="m10 13 4-4m-6 5L6.5 16a3.5 3.5 0 0 0 5 5l4-4a3.5 3.5 0 0 0 0-5m.5-2 1.5-1.5a3.5 3.5 0 0 0-5-5l-3.9 4a3.5 3.5 0 0 0 0 5"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  x: '<path d="m6 6 12 12M18 6 6 18"/>',
  right: '<path d="M4 12h15m-6-6 6 6-6 6"/>',
  chevron: '<path d="m9 5 7 7-7 7"/>',
  qr: '<path d="M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h2v2h-2zm4 0h3v3m-7 1v3h3m1-3h3v3"/><path d="M6 6h1v1H6zm11 0h1v1h-1zM6 17h1v1H6z"/>',
  send: '<path d="m3 10 17-7-6 18-3-8-8-3z"/><path d="m11 13 9-10"/>',
  receive: '<path d="M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5"/>',
  upload: '<path d="M12 17V4m-5 5 5-5 5 5M4 16v4h16v-4"/>',
  file: '<path d="M5 3h9l5 5v13H5zM14 3v5h5m-10 5h6m-6 4h4"/>',
  folder:
    '<path d="M3 6.5A1.5 1.5 0 0 1 4.5 5H9l2 2h8.5A1.5 1.5 0 0 1 21 8.5v9a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z"/>',
  laptop: '<path d="M5 4h14v12H5zm-3 15 3-3h14l3 3H2z"/>',
  phone: '<rect x="6.5" y="2" width="11" height="20" rx="2"/><path d="M10 5h4m-3 14h2"/>',
  device: '<path d="M3 5h13v11H3zm4 14h7"/><rect x="15" y="10" width="6" height="11" rx="1.2"/>',
  check: '<path d="m4 12 5 5L20 6"/>',
  shield: '<path d="m12 3 8 3v5c0 5-5 8-8 10-3-2-8-5-8-10V6z"/><path d="m8 12 3 3 5-6"/>',
  refresh:
    '<path d="M20 6v5h-5M4 18v-5h5"/><path d="M5 9a7.5 7.5 0 0 1 13-3l2 3m-1 6a7.5 7.5 0 0 1-13 3l-2-3"/>',
  copy: '<rect x="8" y="8" width="12" height="13" rx="2"/><path d="M16 8V3H3v13h5"/>',
  camera: '<path d="M3 7h4l2-3h6l2 3h4v13H3z"/><circle cx="12" cy="13" r="3.5"/>',
  image:
    '<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m4 18 5-5 3 3 4-6 5 6"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 6v6l4 2"/>',
  trash: '<path d="M4 6h16M9 6V3h6v3m-9 0 1 15h10l1-15M10 10v7m4-7v7"/>',
  alert: '<path d="M12 3 2 20h20L12 3z"/><path d="M12 9v5m0 3h.01"/>',
  signal: '<path d="M3 16v4m5-8v8m5-12v12m5-16v16"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v6m0-10h.01"/>',
  up: '<path d="M12 20V4m-6 6 6-6 6 6"/>',
  down: '<path d="M12 4v16m-6-6 6 6 6-6"/>',
  more: '<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>',
  review: '<path d="M4 5h16v6H4zm0 10h7v5H4zm11 2 2 2 4-5"/>',
  pause: '<path d="M8 4v16m8-16v16"/>',
  network:
    '<rect x="9" y="2.5" width="6" height="6" rx="1"/><rect x="2" y="16" width="6" height="5" rx="1"/><rect x="16" y="16" width="6" height="5" rx="1"/><path d="M12 9v4m-7 3v-3h14v3"/>',
};
export const icon = (k) =>
  '<svg class="ico" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">' +
  (icoPaths[k] || icoPaths.info) +
  '</svg>';
export function btn(label, act, kind = 'secondary', ic = '', attrs = '') {
  return (
    '<button type="button" class="btn ' +
    kind +
    '" data-action="' +
    esc(act) +
    '" ' +
    attrs +
    '>' +
    (ic ? icon(ic) : '') +
    esc(label) +
    '</button>'
  );
}
export const idAttr = (id) => 'data-id="' + esc(id) + '"';
export const badge = (txt, kind = 'neutral', dot = false) =>
  '<span class="badge ' +
  kind +
  '">' +
  (dot ? '<i class="badge-dot" aria-hidden="true"></i>' : '') +
  esc(txt) +
  '</span>';
export const fileList = (files, max = 80) =>
  '<div class="file-list">' +
  array(files)
    .slice(0, max)
    .map(
      (f) =>
        '<div class="file-row">' +
        icon('file') +
        '<span class="row-copy"><span class="row-title">' +
        esc(f.path || f.name) +
        '</span></span><span class="micro mono">' +
        esc(bytes(f.size)) +
        '</span></div>',
    )
    .join('') +
  (files?.length > max ? '<p class="micro">And ' + (files.length - max) + ' more.</p>' : '') +
  '</div>';

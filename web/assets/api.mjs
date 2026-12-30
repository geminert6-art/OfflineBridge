export class APIError extends Error {
  constructor(message, status = 0, partial = null, missingStageIds = []) {
    super(message);
    this.status = status;
    this.partial = partial;
    this.missingStageIds = missingStageIds;
  }
}
// Only report work positively confirmed by the service. Planned file counts are
// not receipts: a lost remote response could still have produced a peer job.
export function partialReceipt(p) {
  if (!p || typeof p !== 'object') return null;
  if (typeof p.versionId === 'string' && p.versionId && typeof p.path === 'string')
    return {
      kind: 'archive',
      path: p.path,
      versionId: p.versionId,
      archived: p.archived === true,
      newLocalFile: p.newLocalFile === true,
    };
  if (Array.isArray(p.applied) && Array.isArray(p.skipped))
    return {
      kind: 'commit',
      applied: p.applied.length,
      skipped: p.skipped.length,
      versions: Array.isArray(p.versions) ? p.versions.length : 0,
    };
  if (p.status === 'reviewed' || Array.isArray(p.sendIds) || Array.isArray(p.pullIds))
    return {
      kind: 'queue',
      sent: Array.isArray(p.sendIds) ? p.sendIds.length : 0,
      pulled: Array.isArray(p.pullIds) ? p.pullIds.length : 0,
    };
  return null;
}
async function read(r) {
  const content = await r.text();
  let v = null;
  try {
    v = content ? JSON.parse(content) : {};
  } catch {
    if (r.ok) throw new APIError('The service returned unreadable data.', r.status);
  }
  if (!r.ok || v?.ok === false || v?.error) {
    const detail = typeof v?.error === 'string' ? v.error : v?.error?.message || v?.message;
    throw new APIError(
      detail ||
        (r.status === 401 || r.status === 403
          ? 'This local session is not authorized. Reopen OfflineBridge from its launcher.'
          : 'The local service could not complete the request (' + r.status + ').'),
      r.status,
      partialReceipt(v?.partial),
      r.status === 410 && Array.isArray(v?.missingStageIds) &&
        v.missingStageIds.length > 0 && v.missingStageIds.length <= 512 &&
        v.missingStageIds.every((id) => typeof id === 'string' && /^[A-Za-z0-9_-]{32}$/.test(id))
        ? v.missingStageIds
        : [],
    );
  }
  return v || {};
}
const localFetch = (path, opts = {}) =>
  fetch(path, {
    cache: 'no-store',
    credentials: 'same-origin',
    referrerPolicy: 'no-referrer',
    ...opts,
  });
export const validStateTag = (tag) => typeof tag === 'string' && /^[0-9a-f]{64}$/.test(tag);
const receiptKeys = ['offers', 'transfers', 'history'];
export async function state(signal, knownTag = '', knownReceiptsTag = '') {
  const known = validStateTag(knownTag) ? knownTag : '';
  const knownReceipts = validStateTag(knownReceiptsTag) ? knownReceiptsTag : '';
  const headers = { 'X-OfflineBridge-State-Check': '1' };
  if (known) headers['X-OfflineBridge-State-Known'] = known;
  if (knownReceipts) headers['X-OfflineBridge-Receipts-Known'] = knownReceipts;
  const response = await localFetch('/api/state?view=compact', { signal, headers });
  const stateEcho = response.headers.get('X-OfflineBridge-State-Tag');
  const receiptEcho = response.headers.get('X-OfflineBridge-Receipts-Tag');
  const marker = response.headers.get('X-OfflineBridge-Receipts-Unchanged');
  const tag = validStateTag(stateEcho) ? stateEcho : '';
  const receiptTag = validStateTag(receiptEcho) ? receiptEcho : '';
  const invalid = () => new APIError('The local service returned an invalid conditional state response. Reconnect for a full refresh.', response.status);
  if (response.status === 204) {
    if (!known || tag !== known || marker !== null || (knownReceipts && receiptTag !== knownReceipts)) throw invalid();
    return { unchanged:true, receiptsUnchanged:false, raw:null, tag:known, receiptTag:knownReceipts };
  }
  const raw = await read(response);
  if (response.status !== 200 || !raw || typeof raw !== 'object' || Array.isArray(raw)) throw invalid();
  if (marker !== null) {
    if (marker !== '1' || !tag || !knownReceipts || receiptTag !== knownReceipts || receiptKeys.some((k)=>Object.hasOwn(raw,k))) throw invalid();
    return { unchanged:false, receiptsUnchanged:true, raw, tag, receiptTag };
  }
  // Only opt into reuse from a complete tagged block; preserve legacy untagged normalization.
  if (receiptTag && !receiptKeys.every((k)=>Array.isArray(raw[k]))) throw invalid();
  return { unchanged:false, receiptsUnchanged:false, raw, tag, receiptTag:tag?receiptTag:'' };
}
export async function action(action, data = {}, opts = {}) {
  return read(
    await localFetch('/api/action', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action, ...data }),
      ...opts,
    }),
  );
}
export function stage(entry, group, onProgress, signal) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const q = new URLSearchParams({ name: entry.path, size: String(entry.file.size), group });
    xhr.open('POST', '/api/stage?' + q);
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    xhr.withCredentials = true;
    xhr.responseType = 'text';
    const abort = () => xhr.abort();
    if (signal) {
      if (signal.aborted) {
        reject(new DOMException('Canceled', 'AbortError'));
        return;
      }
      signal.addEventListener('abort', abort, { once: true });
    }
    const clean = () => signal?.removeEventListener('abort', abort);
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded, e.total);
    };
    xhr.onerror = () => {
      clean();
      reject(new APIError('The local service disconnected while preparing this file.'));
    };
    xhr.onabort = () => {
      clean();
      reject(new DOMException('Canceled', 'AbortError'));
    };
    xhr.onload = () => {
      clean();
      let obj = {};
      try {
        obj = JSON.parse(xhr.responseText);
      } catch {}
      if (xhr.status < 200 || xhr.status >= 300 || obj.error || !obj.id)
        reject(
          new APIError(
            obj.error?.message || obj.error || 'File staging failed (' + xhr.status + ').',
            xhr.status,
          ),
        );
      else resolve(obj);
    };
    xhr.send(entry.file);
  });
}

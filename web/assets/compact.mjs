// A compact transfer is only a local summary. Never treat its two sampled
// files as the offered manifest or as evidence of a later file's verification.
import { array, completeManifest, direction, fileCount, transferKey, progress } from './ui.mjs';
export const detailRevision = (t) => {
  const { size, done } = progress(t);
  return JSON.stringify([
    transferKey(t),
    t.updatedAt,
    t.status,
    fileCount(t),
    size,
    done,
    t.progress,
    t.applied,
    t.discarded,
    t.orphan,
    t.syncReview,
    t.autoReviewReason,
    t.error,
  ]);
};
export function validateDetail(summary, full, which) {
  if (
    !full ||
    full.id !== summary.id ||
    (full.direction && direction(full) !== which) ||
    full.peerId !== summary.peerId ||
    !completeManifest(full) ||
    fileCount(summary) !== fileCount(full) ||
    progress(summary).size !== progress(full).size
  )
    throw Error('The complete manifest could not be verified. Refresh and try again.');
  const byPath = new Map(full.files.map((f) => [f.path || f.name, f]));
  if (
    byPath.size !== full.files.length ||
    array(summary.files).some((f) => {
      const same = byPath.get(f.path || f.name);
      return !same || same.size !== f.size || same.sha256 !== f.sha256;
    })
  )
    throw Error('The sampled paths differ from the complete manifest. Refresh and try again.');
  return { ...full, direction: which };
}
export const searchTopology = (entries) =>
  entries
    .map((t) => transferKey(t) + ':' + fileCount(t))
    .sort()
    .join('|');
// Debounced user-initiated, local-only lookup. The caller combines complete
// path matches with device/status filters. A slow or failed lookup never
// claims that a truncated manifest has no matching filename.
export class ActivityPathSearch {
  constructor(load, onChange) {
    this.load = load;
    this.onChange = onChange;
    this.key = '';
    this.query = '';
    this.matches = new Set();
    this.pending = false;
    this.failed = '';
    this.timer = null;
    this.request = null;
  }
  stop() {
    clearTimeout(this.timer);
    this.request?.abort();
    this.request = null;
    this.key = '';
    this.query = '';
    this.matches = new Set();
    this.pending = false;
    this.failed = '';
  }
  update(query, entries, enabled = true, force = false) {
    const term = String(query || '').trim();
    if (!enabled || !term || !entries.some((t) => t.manifestTruncated)) {
      this.stop();
      return;
    }
    const key = term + '\n' + searchTopology(entries);
    if (key === this.key && !force) return;
    this.stop();
    this.key = key;
    this.query = term;
    if (new TextEncoder().encode(term).length > 180) {
      this.failed = 'The complete-path search is limited to 180 UTF-8 bytes.';
      return;
    }
    this.pending = true;
    const ctl = new AbortController();
    this.request = ctl;
    this.timer = setTimeout(async () => {
      const timeout = setTimeout(() => ctl.abort(), 8000);
      try {
        const r = await this.load(term, ctl.signal);
        if (this.request !== ctl) return;
        if (!Array.isArray(r?.matches)) throw Error('Invalid search result.');
        this.matches = new Set(r.matches.filter((x) => typeof x === 'string'));
      } catch (_) {
        if (this.request !== ctl) return;
        this.failed =
          'Complete-path search is unavailable. Showing known matches only; refresh to try again.';
      } finally {
        clearTimeout(timeout);
        if (this.request === ctl) {
          this.pending = false;
          this.request = null;
          this.onChange();
        }
      }
    }, 220);
  }
  includes(t, term) {
    return this.query.toLocaleLowerCase() === term && this.matches.has(transferKey(t));
  }
}

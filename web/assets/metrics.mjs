import { direction, isClosed, progress, bytes } from './ui.mjs';
// Observed rates use only changes in actually reported committed byte offsets.
// Do not display an invented speed for pending, idle, completed, or resumed rows.
export class ObservedRates {
  constructor() {
    this.rows = new Map();
  }
  update(transfers, now = performance.now()) {
    const active = new Set();
    for (const t of transfers) {
      const id = direction(t) + ':' + t.id,
        s = String(t.status || '').toLowerCase();
      if (isClosed(s) || !['sending', 'receiving', 'approved', 'running'].includes(s)) continue;
      const { done } = progress(t);
      active.add(id);
      const p = this.rows.get(id);
      if (!p || done < p.done) {
        this.rows.set(id, { done, at: now, changed: 0, rate: 0, events: 0 });
        continue;
      }
      const elapsed = (now - p.at) / 1000;
      if (elapsed < 0.25) continue;
      if (done > p.done) {
        const instant = (done - p.done) / elapsed,
          alpha = 1 - Math.exp(-elapsed / 3);
        p.rate = p.rate > 0 ? p.rate + (instant - p.rate) * alpha : instant;
        p.events++;
        p.changed = now;
        p.at = now;
        p.done = done;
      } else if (p.changed && now - p.changed > 7000) {
        p.rate = 0;
        p.events = 0;
        p.at = now;
      }
    }
    for (const k of this.rows.keys()) if (!active.has(k)) this.rows.delete(k);
  }
  visibleKeys(now = performance.now()) {
    return [...this.rows]
      .filter(([, p]) => p.rate >= 1 && p.events > 0 && now - p.changed <= 7000)
      .map(([k]) => k)
      .sort()
      .join('|');
  }
  text(t, now = performance.now()) {
    const p = this.rows.get(direction(t) + ':' + t.id);
    if (!p || p.rate < 1 || !p.events || now - p.changed > 7000) return '';
    const { size, done } = progress(t);
    const seconds = (size - done) / p.rate;
    return (
      bytes(p.rate) +
      '/s observed' +
      (p.events > 1 && seconds >= 3 && seconds < 86400 ? ' · ~' + duration(seconds) + ' left' : '')
    );
  }
}
export function duration(s) {
  const v = Math.max(0, Math.ceil(s));
  if (v >= 3600) {
    const m = Math.ceil(v / 60);
    return Math.floor(m / 60) + 'h' + (m % 60 ? ' ' + (m % 60) + 'm' : '');
  }
  if (v >= 60) return Math.ceil(v / 60) + 'm';
  return v + 's';
}

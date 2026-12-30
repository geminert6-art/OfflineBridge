import {exactPathAttrs} from './pathDisplay.mjs';
// A preview is immutable. The optional human decision map can select only a
// server-advertised option for the reviewed original path. Defaults are never
// promoted into a destructive change by the browser.
import { array, bytes, esc, safeRelPath } from './ui.mjs';
const captions = Object.freeze({
  'keep-both': 'Keep both versions',
  'use-peer': 'Use peer version',
  'restore-peer': 'Restore missing original',
  'keep-deletion': 'Keep deletion',
});
export const originalPath = (row) => row?.originalPath || row?.original || '';
export const choicesFor = (row) =>
  safeRelPath(originalPath(row))
    ? array(row.choices).filter((x) => Object.hasOwn(captions, x))
    : [];
export function selectedChoice(row, decisions) {
  const choices = choicesFor(row),
    choice = decisions.get(originalPath(row));
  return choices.includes(choice) ? choice : choices[0];
}
export function selectChoice(row, chosen, decisions) {
  const choices = choicesFor(row),
    path = originalPath(row);
  if (!choices.includes(chosen)) return false;
  if (chosen === choices[0]) decisions.delete(path);
  else decisions.set(path, chosen);
  return true;
}
export function decisionNote(row, c) {
  const path = originalPath(row);
  switch (c) {
    case 'use-peer':
      return 'Final destination: ' + path;
    case 'restore-peer':
      return 'Target must still be missing. An existing file will not be overwritten.';
    case 'keep-deletion':
      return 'Do not recreate ' + path + '. The local deletion stays in place.';
    case 'keep-both':
      return (
        'Leave ' +
        path +
        ' unchanged. Save the peer’s bytes separately at ' +
        (row.target || 'the reviewed conflict-copy path') +
        '.'
      );
    default:
      return '';
  }
}
export function conflictControls(row, i, decisions) {
  const options = choicesFor(row),
    chosen = selectedChoice(row, decisions);
  if (options.length < 2) return '';
  const path = originalPath(row),
    existing = row.primaryExpected,
    incoming = row.file || {};
  const digest = (x) => (x?.sha256 ? '<dd class="hash">' + esc(x.sha256) + '</dd>' : '');
  return (
    '<div class="conflict-controls"><label class="field">Resolution for <span '+exactPathAttrs(path)+'>'+esc(path)+'</span><select data-resolution-index="' +
    i +
    '">' +
    options
      .map(
        (o) =>
          '<option value="' +
          o +
          '" ' +
          (o === chosen ? 'selected' : '') +
          '>' +
          esc(captions[o] + (o === options[0] ? ' (default)' : '')) +
          '</option>',
      )
      .join('') +
    '</select></label>' +
    '<p class="micro" data-resolution-note="' +
    i +
    '">' +
    esc(decisionNote(row, chosen)) +
    '</p>' +
    '<details><summary>Compare reviewed versions</summary><dl class="file-meta"><dt>Incoming size</dt><dd>' +
    esc(bytes(incoming.size)) +
    '</dd>' +
    (incoming.sha256 ? '<dt>Incoming SHA-256</dt>' + digest(incoming) : '') +
    (existing
      ? '<dt>Current local size</dt><dd>' +
        esc(bytes(existing.size)) +
        '</dd>' +
        (existing.sha256 ? '<dt>Current local SHA-256</dt>' + digest(existing) : '')
      : '<dt>Original local path</dt><dd>Missing at review</dd>') +
    '</dl></details></div>'
  );
}

export function writesFor(row, decisions) {
  const c = selectedChoice(row, decisions);
  if (c === 'use-peer' || c === 'restore-peer') return true;
  return !['skip', 'keep-deletion', 'keep-local', 'already-applied'].includes(row.kind);
}
export function effectiveDestination(row, decisions) {
  const c = selectedChoice(row, decisions);
  return ['use-peer', 'restore-peer', 'keep-deletion'].includes(c)
    ? originalPath(row)
    : row.target || row.file?.path || row.source || '';
}
export function effectiveReason(row, decisions) {
  const c = selectedChoice(row, decisions),
    changed = decisions.has(originalPath(row));
  if (changed && c === 'use-peer')
    return 'Chosen resolution: replace the reviewed local original with the peer’s version. Save the prior local bytes as a recoverable version.';
  if (changed && c === 'restore-peer')
    return 'Chosen resolution: restore the missing original from the peer. If a file appears at this path, the service refuses the write.';
  return row.reason || '';
}

import {exactPathAttrs} from './pathDisplay.mjs';
// Archiving is one explicitly chosen, local-only operation. It is never a
// side effect of Apply preview or a background policy.
import { btn, bytes, esc, idAttr, safeRelPath } from './ui.mjs';
export function eligibleArchive(row) {
  return (
    !!row &&
    row.kind === 'review-delete' &&
    row.to === 'local' &&
    !!row.local &&
    row.remote == null &&
    safeRelPath(row.path) &&
    row.local.path === row.path
  );
}
export function archiveOption(row, index) {
  if (!eligibleArchive(row)) return '';
  return (
    '<p class="micro archive-default">Default: keep this local copy.</p>' +
    btn(
      'Archive local copy…',
      'review-archive',
      'secondary compact',
      'folder',
      'data-index="' + index + '"',
    )
  );
}
export function archiveConfirmation(row) {
  return (
    '<div class="note"><span class="uppercase-label">One local file</span><strong '+exactPathAttrs(row.path,'row-title')+'>' +
    esc(row.path) +
    '</strong><span class="micro">' +
    esc(bytes(row.local.size)) +
    '</span></div>' +
    '<p>The peer was missing this path at the last comparison. OfflineBridge checks that again and verifies the local bytes before moving this one local file into retained versions. Nothing is removed from the other device.</p>' +
    '<label class="toggle section-gap"><input id="confirm-archive" type="checkbox"><span>Archive this local copy. I can restore its retained bytes from Versions.</span></label>'
  );
}
export function receiptBody(result) {
  return (
    '<dl class="file-meta"><dt>Original path</dt><dd '+exactPathAttrs(result.path)+'>' +
    esc(result.path) +
    '</dd><dt>Recovery version ID</dt><dd class="hash">' +
    esc(result.versionId) +
    '</dd></dl>' +
    (result.newLocalFile
      ? '<p class="note warning">Another app created a new file at the original path. That new local file was not removed.</p>'
      : '')
  );
}
export function receiptButtons(profileId, path) {
  return (
    btn('Compare again', 'preview-sync', 'secondary', 'refresh', idAttr(profileId)) +
    btn(
      'View retained version',
      'archived-versions',
      'primary',
      'clock',
      idAttr(profileId) + ' data-path="' + esc(path) + '"',
    )
  );
}

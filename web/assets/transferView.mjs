import {
  fileCount,
  bytes,
  btn,
  direction,
  esc,
  idAttr,
  isClosed,
  isDone,
  isRetryable,
  plural,
  progress,
  statusText,
  when,
} from './ui.mjs';
export function transferParts(t, { name, canExport, canExportIOS, rate = '' } = {}) {
  const id = t.id,
    pg = progress(t),
    incoming = direction(t) === 'incoming',
    sync = !!(t.profile || t.profileId || t.orphan);
  let foot = btn('Done', 'close', 'secondary');
  if (incoming && t.status === 'pending' && !t.auto && !t.orphan)
    foot += btn('Review offer', 'review-offer', 'primary', 'review', idAttr(id));
  else if (!isClosed(t.status))
    foot = btn('Cancel transfer…', 'confirm-cancel', 'danger', 'x', idAttr(id)) + foot;
  if (!incoming && isRetryable(t.status) && !t.auto)
    foot += btn('Retry', 'retry-transfer', 'primary', 'refresh', idAttr(id));
  if (
    incoming &&
    isDone(t.status) &&
    t.profile &&
    !t.applied &&
    t.syncReview === true &&
    (!t.auto || t.autoReviewReason)
  )
    foot += btn('Review folder update', 'review-incoming', 'primary', 'review', idAttr(id));
  if (incoming && isDone(t.status) && !sync && canExport)
    foot += btn('Save to folder…', 'android-export', 'primary', 'folder');
  if (incoming && isDone(t.status) && !sync && canExportIOS)
    foot += btn('Open inbox in app…', 'ios-files', 'primary', 'folder', idAttr('inbox'));
  if (
    incoming &&
    (t.profileId || t.orphan) &&
    ['completed', 'cancelled', 'rejected'].includes(t.status) &&
    !t.discarded
  )
    foot += btn(
      'Discard private receipt…',
      'confirm-discard-receipt',
      'text compact',
      'trash',
      idAttr(id),
    );
  const meta = (a, b) =>
    '<div class="meta-line"><span>' + esc(a) + '</span><span>' + esc(b) + '</span></div>';
  const body =
    '<div class="meta-grid">' +
    meta(incoming ? 'Sender' : 'Receiver', name || 'Paired device') +
    meta('Status', statusText(t.status)) +
    (t.auto ? meta('Policy', 'Automatic safe folder update') : '') +
    (sync
      ? meta(
          'Folder receipt',
          t.discarded
            ? 'Private copy discarded'
            : t.applied
              ? 'Applied to folder'
              : t.orphan
                ? 'Original link unavailable'
                : t.syncReview
                  ? 'Awaiting review'
                  : 'Staged transfer',
        )
      : '') +
    meta('Files', plural(fileCount(t), 'file') + ' · ' + bytes(pg.size)) +
    (when(t.createdAt) ? meta('Created', when(t.createdAt)) : '') +
    (when(t.updatedAt) ? meta('Updated', when(t.updatedAt)) : '') +
    '</div>' +
    (!isClosed(t.status)
      ? '<progress class="progress" value="' +
        pg.percent +
        '" max="100" aria-label="Bytes committed by receiver"></progress><p class="micro">' +
        esc(bytes(pg.done) + ' of ' + bytes(pg.size) + (rate ? ' · ' + rate : '')) +
        '</p>'
      : '') +
    (t.autoReviewReason
      ? '<p class="note warning"><strong>Automatic update needs review.</strong> ' +
        esc(t.autoReviewReason) +
        (isDone(t.status)
          ? ' Review the downloaded update manually.'
          : ' Cancel this incomplete transfer and preview the folder manually.') +
        '</p>'
      : '') +
    (t.orphan
      ? '<p class="note warning">The original folder link is unavailable. This private receipt cannot be received as an ordinary file offer.</p>'
      : '') +
    (t.error ? '<p class="note error">' + esc(t.error) + '</p>' : '');
  return { body, foot };
}

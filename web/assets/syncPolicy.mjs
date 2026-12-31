// Fixed policy choices. The service remains the authority and validates consent,
// peer/grant identity, limits, unchanged baselines and stage contents.
import { esc, when, plural, btn, idAttr } from './ui.mjs';
export const autoModes = Object.freeze({
  off: ['Manual only', 'Compare and apply only when you choose.'],
  review: [
    'Review only',
    'Compare while OfflineBridge is running. Both devices must enable background comparisons before file lists are shared. No files are transferred automatically.',
  ],
  safe: [
    'Apply safe changes',
    'Both ends must opt in. Verified additions and unchanged-baseline replacements can be applied without asking each time.',
  ],
});
export function modeOf(x) {
  return Object.hasOwn(autoModes, x) ? x : 'off';
}
export function policy(state, id) {
  const p = state.profiles?.find((x) => x.id === id);
  if (!p) return null;
  const status = state.auto?.[id] || {};
  return { p, status, mode: modeOf(p.autoMode || status.mode || 'off') };
}
export function autoStatusBlock({ status, mode }) {
  const checked = when(status.lastCheck),
    next = when(status.nextCheck),
    verified = when(status.lastVerified),
    fullDue = when(status.fullDue);
  return (
    '<section class="policy-state" aria-label="Latest background check"><span class="uppercase-label">Current status</span><strong class="row-title">' +
    esc(autoModes[mode][0]) +
    '</strong><p class="row-desc">' +
    esc(
      status.message ||
        (mode === 'off'
          ? 'No background comparison for this link.'
          : 'Waiting for the service to report its first check.'),
    ) +
    '</p>' +
    (checked || next
      ? '<p class="micro">' +
        esc(
          [checked ? 'Last check ' + checked : '', next ? 'Next check ' + next : '']
            .filter(Boolean)
            .join(' · '),
        ) +
        '</p>'
      : '') +
    (verified || fullDue
      ? '<p class="micro">' +
        esc(
          [
            verified ? 'Last full comparison ' + verified : '',
            fullDue ? 'Full recheck due ' + fullDue : '',
          ]
            .filter(Boolean)
            .join(' · '),
        ) +
        '</p>'
      : '') +
    (status.manual > 0
      ? '<p class="note warning">' +
        esc(plural(status.manual, 'change')) +
        (status.manual === 1 ? ' needs' : ' need') +
        ' manual review. Open Preview to inspect the paths.</p>'
      : '') +
    '</section>'
  );
}
export function policyForm(model, mobilePlatform) {
  const { p, mode } = model;
  return (
    '<div id="policy-status" aria-live="polite">' +
    autoStatusBlock(model) +
    '</div><form id="policy-form" class="form-stack" ' +
    idAttr(p.id) +
    '><fieldset class="policy-modes"><legend>What may happen on this link?</legend>' +
    Object.entries(autoModes)
      .map(
        ([k, [label, desc]]) =>
          '<label class="toggle policy-option"><input type="radio" name="auto-mode" value="' +
          k +
          '" ' +
          (k === mode ? 'checked ' : '') +
          (k === 'safe' && !p.remoteGrantId ? 'disabled' : '') +
          '><span>' +
          esc(label) +
          (k === 'safe' ? '<small data-safe-description>' : '<small>') +
          esc(desc) +
          (k === 'safe' && !p.remoteGrantId
            ? ' First create matching links and preview once to verify their folder identities.'
            : '') +
          '</small></span></label>',
      )
      .join('') +
    '</fieldset><div id="auto-warning" ' +
    (mode === 'safe' ? '' : 'hidden') +
    '><p class="note warning"><strong>Standing permission for this folder only.</strong> Changes at either end can add files or replace a file that has not changed since the last shared baseline. Prior contents are retained as versions. Conflicts and deletions always need review. Automatic batches are limited to 128 files and 512 MiB.</p>' +
    (mobilePlatform === 'ios'
      ? '<p class="micro">Only the private iOS workspace is affected. Import and export selected Files documents yourself. Keep OfflineBridge open because iOS may suspend background transfers.</p>'
      : mobilePlatform
      ? '<p class="micro">Only the private Android workspace is affected. Import and save the external phone folder yourself. Keep the app open or opt in to its visible background notification.</p>'
      : '') +
    '<label class="toggle"><input type="checkbox" id="auto-consent"><span>Allow these changes without a separate approval for each transfer on this link.</span></label></div><div class="actions"><button type="submit" class="btn primary">Save policy</button>' +
    (mode === 'off' ? '' : btn('Check now', 'check-auto', 'secondary', 'refresh', idAttr(p.id))) +
    '</div></form>'
  );
}

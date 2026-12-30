// Strict invitation schema/identity and address policy are service-owned.
// The browser sends untouched raw text and never rewrites ambiguous JSON.
import { esc, fingerprint } from './ui.mjs';
export function rawInvitationText(raw) {
  if (typeof raw !== 'string' || !raw.trim())
    throw Error('Paste the complete OfflineBridge invitation or choose its QR image.');
  if (new TextEncoder().encode(raw).length > 4096)
    throw Error('The invitation is too large. Use a fresh OfflineBridge invitation.');
  return raw;
}
const exact = (o, keys) =>
  o &&
  typeof o === 'object' &&
  !Array.isArray(o) &&
  Object.keys(o).length === keys.length &&
  keys.every((k) => Object.hasOwn(o, k));
export function reviewedCanonicalInvitation(inv) {
  if (
    !exact(inv, ['version', 'device', 'address', 'token', 'expiresAt']) ||
    inv.version !== 1 ||
    !exact(inv.device, ['id', 'name']) ||
    typeof inv.device.id !== 'string' ||
    !/^[a-f0-9]{64}$/i.test(inv.device.id) ||
    typeof inv.device.name !== 'string' ||
    !inv.device.name ||
    typeof inv.address !== 'string' ||
    !inv.address ||
    typeof inv.token !== 'string' ||
    !inv.token ||
    typeof inv.expiresAt !== 'string' ||
    !Number.isFinite(Date.parse(inv.expiresAt))
  )
    throw Error('The local service did not return a complete inspected invitation.');
  assertInvitationCurrent(inv);
  Object.freeze(inv.device);
  return Object.freeze(inv);
}
export function assertInvitationCurrent(inv) {
  if (
    !inv ||
    !Number.isFinite(Date.parse(inv.expiresAt)) ||
    Date.parse(inv.expiresAt) <= Date.now()
  )
    throw Error(
      'This invitation expired. Generate a fresh invitation on the other device and review it again.',
    );
}
export function invitationReviewMarkup(inv) {
  const expiry = new Intl.DateTimeFormat(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    second: '2-digit',
  }).format(new Date(inv.expiresAt));
  return (
    '<div class="meta-grid"><div class="meta-line"><span>Inviting device</span><span>' +
    esc(inv.device.name) +
    '</span></div><div class="meta-line"><span>Local address</span><span>' +
    esc(inv.address) +
    '</span></div><div class="meta-line"><span>Expires (local time)</span><span>' +
    esc(expiry) +
    '</span></div></div>' +
    '<div class="note"><p class="uppercase-label">Inviting device fingerprint</p><span class="fingerprint" id="inviter-fingerprint">' +
    esc(fingerprint(inv.device.id)) +
    '</span></div>' +
    '<form id="join-confirm-form" class="form-stack section-gap"><label class="toggle"><input id="confirm-inviter-fingerprint" type="checkbox" required><span>I recognize this inviting device and checked its full fingerprint on the other device.</span></label><button type="submit" class="btn primary" disabled>Request pairing</button></form>'
  );
}

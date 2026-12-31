import {exactPathAttrs} from './pathDisplay.mjs';
import { btn, esc, idAttr, when } from './ui.mjs';
export const recoveryAttrs = (id, local = false) =>
  idAttr(id) + (local ? ' data-local-recovery="true"' : '');
export function recoveryScope(id, local, grant) {
  if (!id) throw Error('Choose a recovery folder again.');
  if (!local) return { profileId: id };
  if (!grant || grant.id !== id)
    throw Error('The local recovery selection ended. Choose the folder again.');
  return { recoveryId: id };
}
export function localRecoveryForm(mobile) {
  return (
    '<form id="local-recovery-form" class="form-stack">' +
    (mobile === 'ios'
      ? '<p class="note"><strong>iOS private workspace</strong><br>Recover copies retained in the app’s private workspace. No access to another folder or peer is requested.</p>'
      : mobile
      ? '<p class="note"><strong>Android private mirror</strong><br>Recover copies retained in the app’s private mirror. No access to another folder or peer is requested.</p>'
      : '<label class="field">Original folder<input id="recovery-root" required maxlength="4096" autocomplete="off" spellcheck="false" placeholder="Choose or enter the original folder"><small>Select the folder where OfflineBridge created the retained versions, not the application’s data folder.</small></label>' +
        btn(
          'Choose folder…',
          'choose-folder',
          'secondary compact',
          'folder',
          'data-field="recovery-root" data-purpose="recovery"',
        )) +
    '<label class="toggle"><input id="recovery-consent" type="checkbox" required><span>Allow local version recovery in this selected folder for up to 15 minutes.</span></label>' +
    '<button class="btn primary" type="submit" disabled>Browse local versions</button></form>'
  );
}
export const recoveryFolderNote = (grant) =>
  '<div class="note"><strong>Selected local folder</strong><p '+exactPathAttrs(grant.folder,'row-title')+'>' +
  esc(grant.folder) +
  '</p><span class="micro">Local-only recovery · selection expires ' +
  esc(when(grant.expiresAt) || 'after 15 minutes') +
  '</span></div>' +
  recoveryExposureNote(grant);
export function recoveryExposureNote(grant) {
  if (grant?.autoMayShare)
    return '<p class="note warning"><strong>Existing Safe-sync link.</strong> Recovery itself makes no peer request, but a restored file may be included in a separate automatic folder sync later. Turn Safe off first if you do not want that possibility.</p>';
  if (grant?.linkedFolder)
    return '<p class="note">An existing folder link overlaps this folder. Recovery makes no peer request, but a later manually reviewed sync may include restored files.</p>';
  return '';
}
export function linkedRestoreFields(grant) {
  return grant?.autoMayShare
    ? '<label class="toggle section-gap"><input id="confirm-linked-restore" type="checkbox" required><span>I authorize this local recovery even if an existing Safe link may later share the restored bytes.</span></label>'
    : '';
}
export function linkedRestoreConsent(grant, checked) {
  if (!grant?.autoMayShare) return {};
  if (!checked)
    throw Error(
      'Confirm that the existing Safe link may later include the restored bytes, or turn Safe off first.',
    );
  return { confirmLinkedRestore: true };
}
export function recoveryError(e) {
  if (/overlaps.*Safe.*link/i.test(String(e?.message || e)))
    return Error(
      String(e.message) +
        ' Choose folder again to refresh the selection and review its current sharing policy.',
    );
  if (/(?:grant|folder|selection).*(?:replaced|changed|expired)/i.test(String(e?.message || e)))
    return Error(String(e.message) + ' Choose folder again to reselect the original folder.');
  return e;
}
export const chooseRecoveryAgain = () =>
  btn('Choose folder again', 'local-recovery', 'secondary compact', 'folder');

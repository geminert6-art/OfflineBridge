import {exactPathAttrs,pathSpaceNote} from './pathDisplay.mjs';
// Rules are exact portable relative paths, not globs. The service owns the canonical digest.
import { array, esc, plural, safeRelPath } from './ui.mjs';
export function parseExclusions(text) {
  const paths = String(text || '')
    .split(/\r?\n/)
    .filter((s) => s !== '');
  if (paths.length > 128) throw Error('Use at most 128 exclusion paths, one per line.');
  if (paths.reduce((n, p) => n + new TextEncoder().encode(p).length, 0) > 32768)
    throw Error('The combined exclusion paths must be no more than 32 KiB.');
  const invalid = paths.find((p) => !safeRelPath(p));
  if (invalid !== undefined)
    throw Error(
      'Exclusions must be portable relative paths, with slash separators and no wildcards. Check: ' +
        invalid.slice(0, 100),
    );
  return paths;
}
export const androidExclusionsNote = () =>
  '<p class="micro">These rules filter only folder-link network comparison and exchange. Separately chosen Android phone-folder import/export still copies the local mirror according to its own explicit consent; exclusions do not filter that local copy operation.</p>';
const mobileExclusionsNote = (platform) => platform === 'ios'
  ? '<p class="micro">These rules filter only folder-link network comparison and exchange. Importing or exporting user-selected iOS files is a separate action; exclusions do not filter that local copy.</p>'
  : platform ? androidExclusionsNote() : '';
export const exclusionFields = (platform) =>
  '<label class="field">Excluded files/folders <span class="micro">(optional)</span><textarea id="profile-exclusions" rows="4" maxlength="32768" autocomplete="off" spellcheck="false" placeholder=".git&#10;node_modules&#10;.env&#10;private"></textarea><small>One exact relative path or folder per line. Spaces are significant; do not indent rules. For example, <code>.git</code> excludes the root-level directory and all its descendants. Use <code>project/.git</code> for a nested directory. No wildcards, absolute paths or trailing slashes. Both devices must use matching rules.</small></label>' +
  '<p class="micro">Up to 128 paths, 32 KiB total. Capitalization and order do not change the matching rule; redundant descendants are collapsed when saved. Changing rules requires removing and recreating the matching links.</p>' +
  mobileExclusionsNote(platform);
export function exclusionCount(p) {
  const n = array(p?.exclusions).length;
  return n ? plural(n, 'excluded path') : 'No additional exclusions';
}
export function scopeMarkup(p, peer, platform) {
  const rules = array(p?.exclusions);
  return (
    '<div class="meta-grid"><div class="meta-line"><span>Trusted peer</span><span>' +
    esc(peer) +
    '</span></div><div class="meta-line"><span>Selected folder</span><span '+exactPathAttrs(p.root||'App workspace')+'>' +
    esc(p.root || 'App workspace') +
    '</span></div><div class="meta-line"><span>Rules</span><span>' +
    esc(exclusionCount(p)) +
    '</span></div></div>' +
    (rules.length
      ? '<label class="field">Canonical excluded paths<textarea readonly id="scope-rules" rows="' +
        Math.min(8, Math.max(3, rules.length)) +
        '" spellcheck="false">' +
        esc(rules.join('\n')) +
        '</textarea><small>Copy these exact paths when recreating the same rule set on the other device. Each path also excludes descendants and is matched without case distinctions.</small></label>'
      : '<p class="note">No additional exclusions. Included regular files in this dedicated folder may be compared or exchanged with the trusted peer.</p>') +
    (rules.some(pathSpaceNote)?'<div class="note"><strong>Whitespace indicators</strong><p class="micro">The canonical textarea above is the literal copyable rule set; these labels only mark exact edge whitespace.</p>'+rules.filter(pathSpaceNote).map(p=>'<p '+exactPathAttrs(p)+'>'+esc(p)+'</p>').join('')+'</div>':'')+
    '<p>Excluded entries are not part of this link’s folder comparison or exchange. Changing rules requires removing and recreating the matching links with the same rules on both devices. Removing a link does not delete your files.</p>' +
    mobileExclusionsNote(platform)
  );
}

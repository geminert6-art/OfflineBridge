// Distinguish safe indexing-budget refusals from ordinary connectivity issues.
export function comparisonErrorKind(message) {
  const m = String(message || '');
  if (/Synchronization limit exceeded:/i.test(m)) return 'limit';
  if (/folder exclusions.*(?:differ|match|changed)/i.test(m)) return 'exclusions';
  if (/grant.*(?:changed|replaced|no longer|match)|folder identity/i.test(m)) return 'grant';
  return 'connectivity';
}
export function comparisonErrorLead(kind) {
  if (kind === 'limit')
    return 'This comparison exceeded a safe indexing budget, not a connection problem. It stopped without a partial plan or changes to your files. Choose a smaller dedicated folder, or recreate the links using matching exclusions on both devices.';
  if (kind === 'exclusions')
    return 'Both devices must have matching exclusion rules before comparing any file list. Review your saved scope, then remove and recreate the matching links with the same rules if necessary. No source files are deleted.';
  if (kind === 'grant')
    return 'Verify the peer and both selected folders. If a grant was replaced intentionally, remove and recreate the matching links on both devices, then preview again. This does not delete your source files.';
  return 'Check that the peer is connected and that both devices have matching links and folder access.';
}

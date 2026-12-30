// Fixed, origin-bound native capabilities. Reads below ask only for app status;
// no file picker, permission prompt, camera or background service is opened.
import { bytes } from './ui.mjs';

function objectResult(raw) {
  if (typeof raw === 'string') {
    try {
      const data = JSON.parse(raw);
      return data && typeof data === 'object' ? data : { message: raw };
    } catch {
      return { message: raw };
    }
  }
  return raw && typeof raw === 'object' ? raw : {};
}
export async function callNative(bridge, method) {
  const safe = [
    'exportInbox',
    'chooseSyncFolder',
    'syncFolderStatus',
    'importSyncFolder',
    'exportSyncFolder',
    'exportMirrorHistory',
    'forgetSyncFolder',
    'backgroundStatus',
    'enableBackground',
    'disableBackground',
    'canCapturePhoto',
    'sharedStatus',
    'discardShared',
    'openNativeMode',
  ];
  if (!safe.includes(method) || typeof bridge?.[method] !== 'function')
    throw Error('This action is not available in this Android app.');
  return objectResult(await bridge[method]());
}

export const folderLabel = (x) =>
  typeof x?.linked !== 'boolean'
    ? 'Checking folder access…'
    : !x.linked
      ? 'No folder selected'
      : x.granted
        ? 'Connected · read and write access granted'
        : 'Original folder retained · access revoked';
export const backgroundLabel = (x) =>
  typeof x?.enabled !== 'boolean'
    ? 'Background status not yet available.'
    : x.enabled
      ? 'On · visible transfer notification enabled.'
      : 'Off · keep OfflineBridge open during transfers.';
export class AndroidStatus {
  constructor() {
    this.folder = null;
    this.background = null;
    this.camera = null;
    this.share = null;
    this.flight = null;
  }
  async update(bridge) {
    if (!bridge) return false;
    if (this.flight) return this.flight;
    const previous = JSON.stringify([this.folder, this.background, this.camera, this.share]);
    this.flight = Promise.all(
      [
        ['syncFolderStatus', 'folder'],
        ['backgroundStatus', 'background'],
        ['canCapturePhoto', 'camera'],
        ['sharedStatus', 'share'],
      ].map(async ([m, k]) => {
        if (typeof bridge[m] !== 'function') return;
        try {
          const r = await callNative(bridge, m);
          if (r.ok !== false) this[k] = r;
        } catch {
          /* A bridge can become unavailable if Android recreates the activity. */
        }
      }),
    ).then(
      () => JSON.stringify([this.folder, this.background, this.camera, this.share]) !== previous,
    );
    try {
      return await this.flight;
    } finally {
      this.flight = null;
    }
  }
}
export function copyReceipt(r) {
  if (!r || !['complete', 'partial'].includes(r.status)) return null;
  if (
    !['copied', 'skipped', 'conflicts', 'failed'].every(
      (k) => Number.isSafeInteger(r[k]) && r[k] >= 0,
    )
  )
    return null;
  return {
    partial: r.ok === false || r.failed > 0 || r.status === 'partial',
    summary: r.message || '',
    rows: [
      ['Copied', r.copied],
      ['Identical, skipped', r.skipped],
      ['Different versions preserved', r.conflicts],
      ['Failed', r.failed],
      ...(Number.isSafeInteger(r.updated) && r.updated >= 0
        ? [['Baseline-safe mirror replacements', r.updated]]
        : []),
      ...(Number.isSafeInteger(r.mirrorNewer) && r.mirrorNewer >= 0
        ? [['Newer private versions kept', r.mirrorNewer]]
        : []),
      ...(Number.isSafeInteger(r.bytes) && r.bytes >= 0 ? [['Bytes copied', bytes(r.bytes)]] : []),
    ],
  };
}

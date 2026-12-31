import {
  rawInvitationText,
  reviewedCanonicalInvitation,
  invitationReviewMarkup,
} from '../assets/invitation.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import { isIOS, iosFilesAvailable, openIOSFiles } from '../assets/apple.mjs';
test('iOS native file bridge only admits fixed actions with explicit capability and platform', () => {
  const state = {capabilities:{platform:'ios',iosBridge:true}};
  const messages=[];
  const host={webkit:{messageHandlers:{offlineBridgeFiles:{postMessage: (s)=>messages.push(s)}}}};
  assert.equal(isIOS(state),true);
  assert.equal(iosFilesAvailable(state,host),true);
  for (const a of ['inbox','workspace','import']) openIOSFiles(state,host,a);
  assert.deepEqual(messages,['inbox','workspace','import']);
  for (const bad of ['../../private','openURL','https://example.com', {path:'private'},undefined]) {
    assert.throws(()=>openIOSFiles(state,host,bad), /unavailable/);
  }
  assert.throws(()=>openIOSFiles({capabilities:{platform:'android',iosBridge:true}},host,'inbox'), /unavailable/);
  assert.throws(()=>openIOSFiles({capabilities:{platform:'ios'}},host,'inbox'), /unavailable/);
  assert.throws(()=>openIOSFiles(state,{},'inbox'), /unavailable/);
  assert.deepEqual(messages,['inbox','workspace','import']);
});
import {
  esc,
  bytes,
  total,
  shortId,
  when,
  normalizeState,
  safeRelPath,
  qrPayload,
  progress,
  activityRows,
  direction,
  isClosed,
} from '../assets/ui.mjs';
test('HTML untrusted string escaping handles text and quoted attributes', () =>
  assert.equal(
    esc('<img src=x title="Meeting" data-v=\'&\'>'),
    '&lt;img src=x title=&quot;Meeting&quot; data-v=&#39;&amp;&#39;&gt;',
  ));
test('binary units, invalid count and zero dates are explicit', () => {
  assert.equal(bytes(1024), '1 KiB');
  assert.equal(bytes(0), '0 B');
  assert.equal(bytes(-1), 'Unknown size');
  assert.equal(total([{ size: 1 }, { size: 5 }, { size: -3 }]), 6);
  assert.equal(when('0001-01-01T00:00:00Z'), '');
  assert.equal(when('not a date'), '');
});
test('reject incomplete state and normalize null slices', () => {
  assert.throws(() => normalizeState({ self: {} }));
  assert.deepEqual(normalizeState({ self: { id: 'abc' }, peers: null }).peers, []);
});
test('safe portable relative paths', () => {
  for (const s of ['a.txt', 'Folder/a 雪.txt', '.hidden', 'folder/sub/empty.bin'])
    assert.equal(safeRelPath(s), true, s);
  for (const s of [
    '../x',
    '/x',
    'x\\y',
    'C:hi',
    'NUL.txt',
    'sub/COM1',
    'a//b',
    'X.',
    'A?',
    'x\0',
    'CON',
    'x/..',
    'folder/trailing ',
  ])
    assert.equal(safeRelPath(s), false, s);
});
test('JSON QR strings preserve unicode as ASCII', () => {
  const v = {
    version: 1,
    device: { id: 'a'.repeat(64), name: '手機 🌙' },
    address: '192.168.1.5:1204',
    token: 'q'.repeat(43),
    expiresAt: new Date(Date.now() + 60000).toISOString(),
  };
  const q = qrPayload(v);
  assert.match(q, /^[\x20-\x7e]+$/);
  assert.deepEqual(JSON.parse(q), v);
  assert.equal(rawInvitationText(q), q);
  const ambiguous = '{"version":1,"Version":1}';
  assert.equal(rawInvitationText(ambiguous), ambiguous);
  assert.equal(rawInvitationText('https://evil.example'), 'https://evil.example');
  assert.throws(() => rawInvitationText('x'.repeat(4097)));
  assert.throws(
    () => reviewedCanonicalInvitation({ ...v, expiresAt: '2000-01-01T12:00:00Z' }),
    /expired/,
  );
  const canonical = reviewedCanonicalInvitation(v);
  assert.equal(canonical, v);
  assert.equal(Object.isFrozen(canonical.device), true);
  assert.throws(() => reviewedCanonicalInvitation({ ...v, unexpected: 1 }));
  assert.match(invitationReviewMarkup(canonical), /confirm-inviter-fingerprint/);
  assert.doesNotMatch(invitationReviewMarkup(canonical), /q{43}/);
});
test('partial verified progress, duplicate history and direction', () => {
  const f = {
    id: 'x',
    direction: 'outgoing',
    files: [
      { path: 'a', size: 6 },
      { path: 'b', size: 9 },
    ],
    progress: { a: { offset: 6, done: true }, b: { offset: 3 } },
  };
  assert.deepEqual(progress(f), { size: 15, done: 9, percent: 60 });
  assert.equal(activityRows({ transfers: [f], history: [f], offers: [{ id: 'x' }] }).length, 2);
  assert.equal(direction({ direction: 'received' }), 'incoming');
  assert.equal(isClosed('paused'), false);
  assert.equal(shortId('a'.repeat(20)), 'aaaaaaa…aaaaaa');
});

import { ObservedRates, duration } from '../assets/metrics.mjs';
import {
  AndroidStatus,
  callNative,
  copyReceipt,
  folderLabel,
  backgroundLabel,
} from '../assets/android.mjs';
import { modeOf, policy, policyForm, autoStatusBlock } from '../assets/syncPolicy.mjs';
test('observed speed and ETA require actual committed deltas; stale and regressed offsets reset', () => {
  const w = new ObservedRates(),
    row = {
      id: 'x',
      direction: 'outgoing',
      status: 'sending',
      files: [{ path: 'a', size: 1024 * 1024 }],
      progress: { a: { offset: 0 } },
    };
  w.update([row], 1000);
  assert.equal(w.text(row, 2000), '');
  w.update([row], 2000);
  assert.equal(w.text(row, 2100), '');
  row.progress.a.offset = 8192;
  w.update([row], 3000);
  assert.match(w.text(row, 3000), /observed$/);
  row.progress.a.offset = 16384;
  w.update([row], 4000);
  assert.match(w.text(row, 4000), /observed · ~.+ left$/);
  assert.equal(w.text(row, 12000), '');
  row.progress.a.offset = 1;
  w.update([row], 13000);
  assert.equal(w.text(row, 13000), '');
  row.status = 'completed';
  w.update([row], 14000);
  assert.equal(w.rows.size, 0);
  assert.equal(duration(7199), '2h');
  assert.equal(duration(3601), '1h 1m');
  assert.equal(duration(50), '50s');
});
test('Android native metadata reads only fixed non-interactive methods, never a picker or permission', async () => {
  const calls = [],
    bridge = {};
  for (const [m, r] of Object.entries({
    syncFolderStatus: { linked: true, granted: false },
    backgroundStatus: { enabled: false },
    canCapturePhoto: { available: false },
    sharedStatus: { count: 3 },
  }))
    bridge[m] = async () => {
      calls.push(m);
      return JSON.stringify({ ok: true, ...r });
    };
  for (const m of ['chooseSyncFolder', 'enableBackground', 'importSyncFolder', 'discardShared'])
    bridge[m] = () => {
      throw Error('unexpected interactive method');
    };
  const s = new AndroidStatus();
  assert.equal(await s.update(bridge), true);
  assert.equal(await s.update(bridge), false);
  assert.equal(s.share.count, 3);
  assert.match(folderLabel(s.folder), /revoked/);
  assert.match(backgroundLabel(s.background), /^Off/);
  assert.equal(new Set(calls).size, 4);
  await assert.rejects(callNative({ unsafe: () => true }, 'unsafe'), /not available/);
});
test('partial Android copy receipts never appear complete, and failed/unknown counts not invented', () => {
  const r = copyReceipt({
    ok: false,
    status: 'partial',
    copied: 2,
    skipped: 1,
    conflicts: 1,
    failed: 1,
    bytes: 250,
  });
  assert.equal(r.partial, true);
  assert.deepEqual(
    r.rows.find((x) => x[0] === 'Failed'),
    ['Failed', 1],
  );
  assert.equal(copyReceipt({ ok: true, status: 'ready' }), null);
  assert.equal(copyReceipt({ ok: true, status: 'complete', copied: 1 }), null);
});
test('folder policy UI uses only fixed modes; safe background writes require specific confirmation', () => {
  assert.equal(modeOf('unknown'), 'off');
  const p = { id: '1', name: 'Private', autoMode: 'review' },
    model = policy({ profiles: [p], auto: {} }, '1');
  assert.equal(model.mode, 'review');
  assert.equal(policy({ profiles: [p] }, 'other'), null);
  const markup = policyForm(model, true);
  assert.match(markup, /128 files and 512 MiB/);
  assert.match(markup, /only|Only/u);
  assert.match(markup, /Conflicts and deletions always need review/);
  assert.match(markup, /id="auto-consent"/);
});

import { partialReceipt } from '../assets/api.mjs';
import {
  choicesFor,
  selectedChoice,
  selectChoice,
  writesFor,
  decisionNote,
} from '../assets/conflicts.mjs';
import { transferParts } from '../assets/transferView.mjs';
import { shortcutCommand } from '../assets/shortcuts.mjs';
test('conflict overrides use only exact originally reviewed paths and allowed choices; defaults omitted', () => {
  const row = {
      originalPath: '__proto__',
      kind: 'keep-deletion',
      target: 'draft (copy).txt',
      choices: ['keep-deletion', 'restore-peer'],
    },
    decisions = new Map();
  assert.deepEqual(choicesFor(row), ['keep-deletion', 'restore-peer']);
  assert.equal(selectedChoice(row, decisions), 'keep-deletion');
  assert.equal(writesFor(row, decisions), false);
  assert.equal(selectChoice(row, 'use-peer', decisions), false);
  assert.equal(selectChoice(row, 'restore-peer', decisions), true);
  assert.equal(writesFor(row, decisions), true);
  assert.equal(JSON.stringify(Object.fromEntries(decisions)), '{"__proto__":"restore-peer"}');
  assert.match(decisionNote(row, 'restore-peer'), /not be overwritten/);
  assert.equal(selectChoice(row, 'keep-deletion', decisions), true);
  assert.equal(decisions.size, 0);
  assert.deepEqual(choicesFor({ ...row, originalPath: '../bad' }), []);
});
test('partial receipt displays acknowledged work only; planned counts cannot invent success', () => {
  assert.equal(partialReceipt({ ok: true }), null);
  assert.deepEqual(
    partialReceipt({ status: 'reviewed', outgoing: 99, incoming: 81, sendIds: ['1'] }),
    { kind: 'queue', sent: 1, pulled: 0 },
  );
  assert.deepEqual(partialReceipt({ applied: ['a'], skipped: [], versions: ['v'] }), {
    kind: 'commit',
    applied: 1,
    skipped: 0,
    versions: 1,
  });
});
test('stale/orphan sync receipt never offers alternate ordinary inbox acceptance or export', () => {
  const r = transferParts(
    { id: 'r', direction: 'incoming', status: 'completed', profileId: '', orphan: true, files: [] },
    { name: 'Peer', canExport: true },
  );
  assert.match(r.body, /Original link unavailable/);
  assert.match(r.foot, /Discard private receipt/);
  assert.doesNotMatch(r.foot, /Save to folder/);
  const q = transferParts(
    { id: 'r', direction: 'outgoing', status: 'paused', auto: true },
    { name: 'Peer' },
  );
  assert.doesNotMatch(q.foot, /Retry/);
});
test('optional keyboard navigation never intercepts typing, browser-only modifiers or AltGr', () => {
  assert.equal(shortcutCommand({ code: 'Digit1' }), null);
  const e = { code: 'Digit2', ctrlKey: true, altKey: true };
  assert.deepEqual(shortcutCommand(e), { kind: 'route', value: 'sync' });
  assert.equal(shortcutCommand({ ...e, target: { closest: () => ({}) } }), null);
  assert.equal(shortcutCommand({ ...e, getModifierState: () => true }), null);
  assert.equal(shortcutCommand({ ...e, repeat: true }), null);
});

import fs from 'node:fs';
import { effectiveDestination, effectiveReason } from '../assets/conflicts.mjs';
test('choice row target and reason immediately represent effective primary writes, not old preserve-both proposal', () => {
  const row = {
      originalPath: 'notes/intro.md',
      target: 'notes/intro (other).md',
      kind: 'conflict',
      reason: 'Keep both versions under separate names.',
      choices: ['keep-both', 'use-peer'],
    },
    d = new Map();
  assert.equal(effectiveDestination(row, d), row.target);
  assert.equal(effectiveReason(row, d), row.reason);
  selectChoice(row, 'use-peer', d);
  assert.equal(effectiveDestination(row, d), row.originalPath);
  assert.match(effectiveReason(row, d), /replace the reviewed local original/);
  selectChoice(row, 'keep-both', d);
  assert.equal(effectiveDestination(row, d), row.target);
});
test('both theme token sets meet 4.5:1 on main text and 3:1 on the focus ring against paper', () => {
  const css = fs.readFileSync(new URL('../assets/style.css', import.meta.url), 'utf8');
  const colors = (sel) =>
    Object.fromEntries(
      [...css.match(sel)[1].matchAll(/--([\w-]+):\s*(#[0-9a-f]{6});/g)].map((m) => [m[1], m[2]]),
    );
  const light = colors(/:root\s*\{([^}]+)\}/),
    dark = { ...light, ...colors(/:root\[data-theme='dark'\]\s*\{([^}]+)\}/) };
  const lum = (c) =>
    c
      .slice(1)
      .match(/../g)
      .map((x) => parseInt(x, 16) / 255)
      .map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
      .reduce((n, x, i) => n + x * [0.2126, 0.7152, 0.0722][i], 0);
  const pairs = [
    ['ink', 'bg'],
    ['dim', 'bg'],
    ['faint', 'surface'],
    ['green-fg', 'green'],
    ['mint-ink', 'mint'],
    ['amber-ink', 'amber'],
    ['danger', 'rose'],
    ['hero-sub', 'hero'],
    ['hero-text', 'hero'],
    ['focus', 'bg'],
  ];
  for (const theme of [light, dark])
    for (const [f, b] of pairs) {
      const vals = [lum(theme[f]), lum(theme[b])].sort((a, c) => c - a);
      const contrast = (vals[0] + 0.05) / (vals[1] + 0.05);
      assert(contrast >= (f === 'focus' ? 3 : 4.5), f + ' / ' + b + ' actual ratio ' + contrast);
    }
});

import { eligibleArchive, archiveOption } from '../assets/archive.mjs';
test('recoverable archive control is local-only, unchanged-survivor-only and opt-in', () => {
  const row = {
    kind: 'review-delete',
    to: 'local',
    path: 'letter.txt',
    local: { path: 'letter.txt', size: 32 },
  };
  assert.equal(eligibleArchive(row), true);
  for (const change of [
    { to: 'remote' },
    { remote: row.local },
    { local: null },
    { kind: 'delete-conflict' },
    { path: '../x' },
    { local: { path: 'other' } },
  ]) {
    assert.equal(eligibleArchive({ ...row, ...change }), false);
    assert.equal(archiveOption({ ...row, ...change }, 1), '');
  }
  assert.match(archiveOption(row, 3), /Default: keep this local copy/);
  assert.deepEqual(partialReceipt({ path: 'letter.txt', versionId: 'a1' }), {
    kind: 'archive',
    path: 'letter.txt',
    versionId: 'a1',
    archived: false,
    newLocalFile: false,
  });
});

import { completeManifest, fileCount, transferKey } from '../assets/ui.mjs';
import { ActivityPathSearch, validateDetail } from '../assets/compact.mjs';
test('compact counts and offsets represent complete manifest, not sample paths', () => {
  const summary = {
    id: 'ab',
    peerId: 'p',
    direction: 'outgoing',
    status: 'sending',
    fileCount: 3,
    totalBytes: 3072,
    doneBytes: 2050,
    manifestTruncated: true,
    files: [
      { path: 'a', size: 1024 },
      { path: 'b', size: 1024 },
    ],
    progress: { a: { offset: 1024 }, b: { offset: 1024 } },
  };
  assert.equal(fileCount(summary), 3);
  assert.deepEqual(progress(summary), { size: 3072, done: 2050, percent: 67 });
  assert.equal(completeManifest(summary), false);
  const full = {
    ...summary,
    files: [...summary.files, { path: 'hidden', size: 1024 }],
    manifestTruncated: false,
  };
  assert.equal(completeManifest(full), true);
  assert.equal(transferKey(validateDetail(summary, full, 'outgoing')), 'outgoing:ab');
  assert.throws(() => validateDetail(summary, { ...full, files: summary.files }, 'outgoing'));
  assert.throws(() => validateDetail(summary, { ...full, id: 'different' }, 'outgoing'));
  assert.throws(() => validateDetail(summary, { ...full, peerId: 'other' }, 'outgoing'));
  assert.throws(() => validateDetail(summary, { ...full, totalBytes: 5 }, 'outgoing'));
});
test('complete-path search cancels stale queries and distinguishes lookup failure', async () => {
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const entries = [{ id: 'ab', fileCount: 3, manifestTruncated: true }];
  const calls = [];
  let resolveFirst;
  const matcher = new ActivityPathSearch(
    (query, signal) => {
      calls.push(query);
      if (query === 'first') return new Promise((resolve) => (resolveFirst = resolve));
      if (query === 'broken') return Promise.reject(Error('test'));
      return Promise.resolve({ matches: ['outgoing:ab'] });
    },
    () => {},
  );
  matcher.update('first', entries);
  await sleep(260);
  matcher.update('second', entries);
  resolveFirst({ matches: ['outgoing:wrong'] });
  await sleep(260);
  assert.deepEqual(calls, ['first', 'second']);
  assert.equal(matcher.includes(entries[0], 'second'), true);
  assert.equal(matcher.includes(entries[0], 'first'), false);
  matcher.update('broken', entries);
  await sleep(260);
  assert.match(matcher.failed, /unavailable/);
  assert.equal(matcher.includes(entries[0], 'broken'), false);
  matcher.stop();
});

import { stageStats } from '../assets/staged.mjs';
test('staged inventory aggregate remains accurate despite eight preview copies', () => {
  const sample = [{ size: 4 }, { size: 6 }];
  assert.deepEqual(stageStats({ staged: sample, stagedCount: 512, stagedBytes: 4096 }), {
    count: 512,
    size: 4096,
  });
  assert.deepEqual(stageStats({ staged: sample }), { count: 2, size: 10 });
});

test('metadata-only check distinguishes last full verification from observation and future due time', () => {
  const past = '2026-12-29T20:00:00Z',
    future = '2026-12-29T20:15:00Z';
  const html = autoStatusBlock({
    mode: 'review',
    status: {
      message: 'Metadata only; not rehashed',
      lastCheck: future,
      lastVerified: past,
      fullDue: future,
    },
  });
  assert.match(html, /Last check/);
  assert.match(html, /Last full comparison/);
  assert.match(html, /Full recheck due/);
  assert.match(html, /not rehashed/);
  const zero = autoStatusBlock({
    mode: 'off',
    status: { lastVerified: '0001-01-01T00:00:00Z', fullDue: '0001-01-01T00:00:00Z' },
  });
  assert.doesNotMatch(zero, /Last full comparison|Full recheck due/);
});

import {
  recoveryScope,
  localRecoveryForm,
  recoveryAttrs,
  recoveryExposureNote,
  linkedRestoreFields,
  linkedRestoreConsent,
  recoveryError,
} from '../assets/recovery.mjs';
test('local recovery grants and linked profiles exclusive; Android no path input', () => {
  assert.deepEqual(recoveryScope('a', false, null), { profileId: 'a' });
  assert.deepEqual(recoveryScope('b', true, { id: 'b' }), { recoveryId: 'b' });
  assert.throws(() => recoveryScope('b', true, { id: 'other' }));
  assert.match(recoveryAttrs('b', true), /data-local-recovery="true"/);
  assert.match(localRecoveryForm(false), /id="recovery-root"/);
  assert.doesNotMatch(localRecoveryForm(true), /id="recovery-root"|data-purpose="recovery"/);
  assert.match(localRecoveryForm(true), /Android private mirror/);
});
test('local recovery inside a Safe link needs explicit consent, not a claim of perpetual locality', () => {
  const safe = { linkedFolder: true, autoMayShare: true },
    linked = { linkedFolder: true, autoMayShare: false };
  assert.match(recoveryExposureNote(safe), /automatic folder sync later/);
  assert.match(recoveryExposureNote(linked), /later manually reviewed sync/);
  assert.equal(linkedRestoreFields(linked), '');
  assert.match(linkedRestoreFields(safe), /confirm-linked-restore/);
  assert.throws(() => linkedRestoreConsent(safe, false), /Safe link/);
  assert.deepEqual(linkedRestoreConsent(safe, true), { confirmLinkedRestore: true });
  assert.deepEqual(linkedRestoreConsent(linked, true), {});
  assert.match(
    recoveryError(Error('this folder overlaps an enabled Safe link')).message,
    /Choose folder again/,
  );
  assert.match(
    recoveryError(Error('this original folder now overlaps a Safe automatic link')).message,
    /Choose folder again/,
  );
  assert.match(recoveryError(Error('folder grant was replaced')).message, /Choose folder again/);
});
import { parseExclusions, exclusionFields, scopeMarkup } from '../assets/exclusions.mjs';
test('exclusion rules preserve portable exact path spelling and enforce limit', () => {
  assert.deepEqual(parseExclusions('.git\n\nnode_modules\r\nprivate/nested\n.env'), [
    '.git',
    'node_modules',
    'private/nested',
    '.env',
  ]);
  assert.deepEqual(parseExclusions(' private'), [' private']);
  assert.deepEqual(parseExclusions('\u00a0\n\n'), ['\u00a0']);
  assert.throws(() => parseExclusions(' '));
  assert.throws(() => parseExclusions('\t'));
  for (const bad of [
    'C:/windows',
    '../private',
    '/root',
    'private/',
    'src/*',
    '*.tmp',
    'foo\\bar',
    './private',
    'a//b',
    'a?b',
    'bad ',
  ])
    assert.throws(() => parseExclusions(bad));
  assert.throws(() =>
    parseExclusions(Array.from({ length: 129 }, (_, i) => 'folder' + i).join('\n')),
  );
  assert.throws(() =>
    parseExclusions(
      Array.from({ length: 128 }, (_, i) => 'x'.repeat(200) + '/' + 'y'.repeat(100) + i).join('\n'),
    ),
  );
  assert.match(exclusionFields(true), /Android phone-folder import\/export/);
  assert.doesNotMatch(exclusionFields(false), /Android phone-folder/);
  assert.match(
    scopeMarkup({ exclusions: ['private', '.env'], root: 'C:\\Work' }, 'Lab', false),
    /private\n\.env/,
  );
});
test('exact shared portable validator matches depth and reserved-name rules without trimming', () => {
  for (const s of [' lead.txt', 'folder/ lead.txt', 'emoji 🌙.txt', 'COM10', 'LPT11', 'conform'])
    assert.equal(safeRelPath(s), true, s);
  for (const s of [
    '.offlinebridge',
    '.offlinebridge-journal',
    'folder/.OfflineBridge.rec',
    'COM0',
    'LPT0',
    'COM¹.txt',
    'LPT²',
    'CONIN$',
    'CLOCK$',
    'CON .txt',
    'bad\u2028x',
    'bad\u2029x',
    'bad\ufffdx',
    'bad\ud800x',
    Array(33).fill('a').join('/'),
  ])
    assert.equal(safeRelPath(s), false, s);
});
import { comparisonErrorKind, comparisonErrorLead } from '../assets/comparisonError.mjs';
test('typed comparison budget error is not presented as a connectivity failure', () => {
  assert.equal(
    comparisonErrorKind(
      'peer returned 409: Synchronization limit exceeded: 16,384 included files per linked folder.',
    ),
    'limit',
  );
  assert.match(comparisonErrorLead('limit'), /smaller dedicated folder|matching exclusions/);
  assert.match(comparisonErrorLead('limit'), /not a connection problem/);
  assert.equal(comparisonErrorKind('linked folder exclusions differ'), 'exclusions');
});

import { inspectQRImageHeader, MAX_QR_IMAGE_BYTES } from '../assets/qrImage.mjs';
const qrHeaders = {
  png: 'iVBORw0KGgoAAAANSUhEUgAAAAcAAAAFCAIAAAAG+GGPAAAAFElEQVR4nGP8//8/AwZgwhSiiigARV8DB+xgrF0AAAAASUVORK5CYII=',
  jpeg: '/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/2wBDAQkJCQwLDBgNDRgyIRwhMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjL/wAARCAAFAAcDASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwD3+iiigD//2Q==',
  webp: 'UklGRh4AAABXRUJQVlA4TBEAAAAvBgABAAfQ//73v/+BiOh/AAA=',
  animatedpng:
    'iVBORw0KGgoAAAANSUhEUgAAAAcAAAAFCAIAAAAG+GGPAAAACGFjVEwAAAACAAAAAPONk3AAAAAaZmNUTAAAAAAAAAAHAAAABQAAAAAAAAAAAAEAFAAAW2fQ2gAAABRJREFUeJxj/P//PwMGYMIUooooAEVfAwfsYKxdAAAAGmZjVEwAAAABAAAABwAAAAUAAAAAAAAAAAABABQAAMAUOg4AAAAQZmRBVAAAAAJ4nGNgoCcAAABuAAEoa1V7AAAAAElFTkSuQmCC',
  animatedwebp:
    'UklGRpQAAABXRUJQVlA4WAoAAAACAAAABgAABAAAQU5JTQYAAAAAAAAAAABBTk1GMAAAAAAAAAAAAAYAAAQAADIAAAJWUDggGAAAADABAJ0BKgcABQABQCYlpAADcAD+/PQAAEFOTUYwAAAAAAAAAAAABgAABAAAMgAAAFZQOCAYAAAANAEAnQEqBwAFAAAAJiWkAANwAP79NmgA',
};
const qrBytes = (name) => Uint8Array.from(Buffer.from(qrHeaders[name], 'base64'));
test('QR decoder admits bounded actual still PNG/JPEG/WebP headers only', () => {
  for (const name of ['png', 'jpeg', 'webp']) {
    const b = qrBytes(name);
    assert.deepEqual(inspectQRImageHeader(b), { width: 7, height: 5, mime: 'image/' + name });
    assert.throws(() => inspectQRImageHeader(b.slice(0, -1)));
  }
  assert.throws(() => inspectQRImageHeader(qrBytes('animatedpng')));
  assert.throws(() => inspectQRImageHeader(qrBytes('animatedwebp')));
  assert.throws(() => inspectQRImageHeader(new Uint8Array(MAX_QR_IMAGE_BYTES + 1)));
  assert.throws(() => inspectQRImageHeader(new TextEncoder().encode('not an image payload')));
  const png = qrBytes('png');
  new DataView(png.buffer).setUint32(16, 5000);
  assert.throws(() => inspectQRImageHeader(png));
  const jpg = qrBytes('jpeg');
  const sof = jpg.findIndex((x, i) => x === 0xff && jpg[i + 1] === 0xc0);
  assert.ok(sof > 0);
  new DataView(jpg.buffer).setUint16(sof + 7, 5000);
  assert.throws(() => inspectQRImageHeader(jpg));
  const webp = qrBytes('webp');
  const d = new DataView(webp.buffer);
  d.setUint32(21, (d.getUint32(21, true) & ~0x3fff) | 5000, true);
  assert.throws(() => inspectQRImageHeader(webp));
});

import {StateRefreshQueue} from '../assets/refreshQueue.mjs';
import {pathSpaceNote,exactPathTitle,exactPathAria,exactPathAttrs} from '../assets/pathDisplay.mjs';
test('forced state checks coalesce after older poll and await a genuinely newer response',async()=>{
 const reads=[],releases=[];const q=new StateRefreshQueue(force=>new Promise(resolve=>{reads.push(force);releases.push(resolve);}));
 const old=q.request(false);await Promise.resolve();const force1=q.request(true),force2=q.request(true);
 assert.equal(force1,force2);assert.deepEqual(reads,[false]);await q.request(false);
 let done=false;force1.then(()=>{done=true;});releases.shift()('stale');await old;await Promise.resolve();await Promise.resolve();
 assert.deepEqual(reads,[false,true]);assert.equal(done,false);releases.shift()('fresh');
 assert.equal(await force1,'fresh');assert.equal(await force2,'fresh');assert.deepEqual(reads,[false,true]);
 const next=q.request(false);await Promise.resolve();const later=q.request(true);releases.shift()('older');await next;await Promise.resolve();await Promise.resolve();
 assert.deepEqual(reads,[false,true,false,true]);releases.shift()('newest');assert.equal(await later,'newest');
});
test('visible whitespace indicators preserve literal names and accessible exact labels',()=>{
 assert.equal(pathSpaceNote('history.txt'),'');
 assert.equal(pathSpaceNote(' history.txt'),'leading 1 space');
 assert.equal(pathSpaceNote('history.txt\u00a0'),'trailing 1 NBSP');
 assert.equal(pathSpaceNote('\u00a0'),'whitespace-only: 1 NBSP');
 assert.match(pathSpaceNote('sub/ name.txt'),/Part 2 leading 1 space/);
 assert.match(exactPathTitle(' history.txt'),/⟦ history.txt⟧/);
 assert.notEqual(exactPathAria('Show versions of ',' history.txt'),exactPathAria('Show versions of ','history.txt'));
 assert.match(exactPathAttrs(' history.txt'),/data-path-space="leading 1 space"/);
 assert.doesNotMatch(exactPathAttrs('history.txt'),/data-path-space/);
 assert.match(exclusionFields(false),/Spaces are significant; do not indent rules/);
});

import { needsScrollableFocus } from '../assets/scrollRegions.mjs';
test('only actually clipped lists without focusable rows need a keyboard stop', () => {
  assert.equal(needsScrollableFocus(true, false), true);
  for (const [clipped, hasControl] of [[true, true], [false, false], [false, true]])
    assert.equal(needsScrollableFocus(clipped, hasControl), false);
});

import { needsFastTransferPoll, statePollDelay } from '../assets/pollCadence.mjs';
test('quiet receipt poll allowlist is exact; unfamiliar nonterminal statuses stay fast', () => {
  for (const status of ['pending','waiting','paused','completed','complete','done','succeeded','failed','error','rejected','cancelled','canceled'])
    assert.equal(needsFastTransferPoll(status),false,status);
  for (const status of ['queued','sending','receiving','approved','accepted','retrying','running','reconnecting','interrupted','unknown','PENDING','waiting ','',null,undefined])
    assert.equal(needsFastTransferPoll(status),true,String(status));
});
test('visibility and connection override deliberate fast/quiet scheduling without wire changes', () => {
  const one=(status)=>[{status}];
  const defaults={hidden:false,connected:true};
  const d=(extra={})=>statePollDelay({...defaults,...extra});
  for (const flags of [{staging:true},{pairing:true},{modalOpen:true},{transfers:one('sending')},{transfers:one('unknown')},{transfers:[null]}]) {
    assert.equal(d(flags),1250);
    assert.equal(d({...flags,connected:false}),3500);
    assert.equal(d({...flags,connected:false,hidden:true}),10000);
  }
  assert.equal(d(),2300);
  assert.equal(d({transfers:[...one('pending'),...one('waiting'),...one('paused'),...one('completed')]}),2300);
  assert.equal(d({transfers:[...Array.from({length:224},()=>({status:'completed'})),{status:'pending'}]}),2300);
  assert.equal(d({transfers:[{status:'waiting'},{status:'receiving'}]}),1250);
});

import { state as requestCompactState, validStateTag } from '../assets/api.mjs';
test('conditional compact state and receipt block enforce exact sent tags; force/reconnect and malformed responses fail safe', async()=>{
 const a='a'.repeat(64),b='b'.repeat(64),c='c'.repeat(64),x='d'.repeat(64),y='e'.repeat(64);
 const first={self:{id:'one'},offers:[],transfers:[],history:[]};
 const second={...first,transfers:[{id:'changed'}]};const meta={self:{id:'one'},peers:[{id:'other'}]};const legacy={self:{id:'one'},transfers:[]};
 const reply=(status,raw,st,rt,mark)=>{const headers={};if(st!==undefined)headers['X-OfflineBridge-State-Tag']=st;if(rt!==undefined)headers['X-OfflineBridge-Receipts-Tag']=rt;if(mark!==undefined)headers['X-OfflineBridge-Receipts-Unchanged']=mark;return new Response(status===204?null:JSON.stringify(raw),{status,headers});};
 const replies=[
  reply(200,first,a,x),reply(204,null,a,x),reply(200,meta,b,x,'1'),reply(200,second,c,y),
  reply(200,legacy),reply(200,first,a,x.toUpperCase()),
  reply(200,meta,b,x,'1'),reply(200,meta,b,y,'1'),reply(200,{...meta,offers:[]},b,x,'1'),reply(200,meta,undefined,x,'1'),
  reply(200,first,b,x,'0'),reply(200,legacy,b,x),reply(200,{...first,history:null},b,x),
  reply(204,null,a,y),reply(204,null,a),reply(204,null,a,x),reply(204,null,b,x),reply(204,null,a,x,'1'),
  reply(204,null,a,x),new Response('{bad JSON',{status:200}),new Response(JSON.stringify({error:'Denied'}),{status:403}),reply(200,second,c,y)];
 const calls=[],prior=globalThis.fetch,ctl=new AbortController();globalThis.fetch=async(path,opts)=>{calls.push({path,opts});return replies.shift();};
 const full=(raw,tag,receiptTag)=>({unchanged:false,receiptsUnchanged:false,raw,tag,receiptTag});
 try {
  assert.equal(validStateTag(a),true);for(const bad of ['', 'g'.repeat(64),a.toUpperCase(),' '+a,null,undefined])assert.equal(validStateTag(bad),false);
  assert.deepEqual(await requestCompactState(ctl.signal),full(first,a,x));
  assert.deepEqual(await requestCompactState(ctl.signal,a,x),{unchanged:true,receiptsUnchanged:false,raw:null,tag:a,receiptTag:x});
  assert.deepEqual(await requestCompactState(ctl.signal,a,x),{unchanged:false,receiptsUnchanged:true,raw:meta,tag:b,receiptTag:x});
  assert.deepEqual(await requestCompactState(ctl.signal,b,x),full(second,c,y));
  assert.deepEqual(await requestCompactState(ctl.signal,c,y),full(legacy,'',''));
  assert.deepEqual(await requestCompactState(ctl.signal,'invalid',x.toUpperCase()),full(first,a,''));
  await assert.rejects(requestCompactState(ctl.signal,a),{status:200});
  for(let i=0;i<6;i++)await assert.rejects(requestCompactState(ctl.signal,a,x),{status:200});
  await assert.rejects(requestCompactState(ctl.signal,a,x),{status:204});
  await assert.rejects(requestCompactState(ctl.signal,a,x),{status:204});
  await assert.rejects(requestCompactState(ctl.signal),{status:204});
  await assert.rejects(requestCompactState(ctl.signal,a,x),{status:204});
  await assert.rejects(requestCompactState(ctl.signal,a,x),{status:204});
  assert.deepEqual(await requestCompactState(ctl.signal,a),{unchanged:true,receiptsUnchanged:false,raw:null,tag:a,receiptTag:''});
  await assert.rejects(requestCompactState(ctl.signal,a,x),{status:200});await assert.rejects(requestCompactState(ctl.signal,a,x),{status:403});
  assert.deepEqual(await requestCompactState(ctl.signal),full(second,c,y));
  for(const {path,opts} of calls){assert.equal(path,'/api/state?view=compact');assert.equal(opts.headers['X-OfflineBridge-State-Check'],'1');assert.equal(opts.cache,'no-store');assert.equal(opts.credentials,'same-origin');assert.equal(opts.signal,ctl.signal);}
  for(const index of [0,5,15,21]) {assert.equal(calls[index].opts.headers['X-OfflineBridge-State-Known'],undefined);assert.equal(calls[index].opts.headers['X-OfflineBridge-Receipts-Known'],undefined);}
  assert.equal(calls[1].opts.headers['X-OfflineBridge-Receipts-Known'],x);
  assert.equal(calls[3].opts.headers['X-OfflineBridge-State-Known'],b);
  assert.equal(calls[3].opts.headers['X-OfflineBridge-Receipts-Known'],x);
  assert.equal(replies.length,0);
 }finally{globalThis.fetch=prior;}
});

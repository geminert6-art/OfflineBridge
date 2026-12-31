import * as api from './api.mjs';
import { isIOS, iosFilesAvailable, openIOSFiles } from './apple.mjs';
import {bindScrollableRegions} from './scrollRegions.mjs';
import {StateRefreshQueue} from './refreshQueue.mjs';
import { statePollDelay } from './pollCadence.mjs';
import {exactPathAttrs,decorateExactPath} from './pathDisplay.mjs';
import {
  rawInvitationText,
  reviewedCanonicalInvitation,
  assertInvitationCurrent,
  invitationReviewMarkup,
} from './invitation.mjs';
import { MAX_QR_IMAGE_BYTES, MAX_QR_IMAGE_PIXELS, inspectQRImageHeader } from './qrImage.mjs';
import { ActivityPathSearch, detailRevision, validateDetail } from './compact.mjs';
import {
  eligibleArchive,
  archiveOption,
  archiveConfirmation,
  receiptBody,
  receiptButtons,
} from './archive.mjs';
import { mountVersionInventory } from './versions.mjs';
import { parseExclusions, exclusionFields, exclusionCount, scopeMarkup } from './exclusions.mjs';
import { comparisonErrorKind, comparisonErrorLead } from './comparisonError.mjs';
import {
  recoveryAttrs,
  recoveryScope,
  localRecoveryForm,
  recoveryFolderNote,
  chooseRecoveryAgain,
  linkedRestoreFields,
  linkedRestoreConsent,
  recoveryError,
} from './recovery.mjs';
import { shortcutCommand, shortcutHelp } from './shortcuts.mjs';
import { transferParts } from './transferView.mjs';
import {
  choicesFor,
  conflictControls,
  decisionNote,
  effectiveDestination,
  effectiveReason,
  originalPath,
  selectChoice,
  selectedChoice,
  writesFor,
} from './conflicts.mjs';
import { autoModes, autoStatusBlock, modeOf, policy, policyForm } from './syncPolicy.mjs';
import {
  AndroidStatus,
  backgroundLabel,
  callNative,
  copyReceipt,
  folderLabel,
} from './android.mjs';
import { mountFiles } from './files.mjs';
import { stageStats, mountStagedPages } from './staged.mjs';
import { ObservedRates } from './metrics.mjs';
import {
  esc,
  array,
  bytes,
  total,
  fileCount,
  completeManifest,
  shortId,
  fingerprint,
  plural,
  when,
  normalizeState,
  direction,
  statusText,
  isDone,
  isClosed,
  isRetryable,
  progress,
  activityRows,
  safeRelPath,
  qrPayload,
  icon,
  btn,
  idAttr,
  badge,
  fileList,
} from './ui.mjs';

const $ = (q, root = document) => root.querySelector(q);
const main = $('#main'),
  modal = $('#dialog'),
  panel = $('#dialog-content'),
  toastBox = $('#toast'),
  serviceBox = $('#service-banner');
const modalScrollRegions=bindScrollableRegions(panel);
const observedRates = new ObservedRates();
let visibleRateKeys = '';
const androidStatus = new AndroidStatus();
let ledgerQuery = '',
  ledgerPage = 0,
  ledgerDebounce = 0;
const pathSearch = new ActivityPathSearch(
  (query, signal) => api.action('activitySearch', { query }, { signal }),
  () => {
    if (current === 'activity') render();
  },
);
const MAX_FILES = 512,
  MAX_FILE = 64 * 1024 ** 3,
  MAX_OFFER = 128 * 1024 ** 3;
const views = {
  desk: ['Transfer desk', 'desk'],
  sync: ['Folder links', 'sync'],
  activity: ['Activity', 'activity'],
};
let disposeVersionInventory = null;
let disposeStagePages = null;
let archiveRequest = null;
let reviewedInvitation = null,
  qrDecodeAttempt = 0;
const previewFailures = new Map();
let localRecoveryGrant = null;
let pendingInviteCancel = Promise.resolve(),
  quitting = false,
  triggerFocus = null;
let current = Object.hasOwn(views, location.hash.slice(1)) ? location.hash.slice(1) : 'desk';
let S = null,
  digest = '',
  stateTag = '',
  receiptTag = '',
  connected = false,
  lastError = '',
  activeDialog = '',
  returnFocus = null,
  invite = null,
  preview = null;
let queue = [],
  selected = '',
  staging = false,
  submittingOffer = false,
  stageController = null,
  stagePosition = '',
  filter = 'all',
  toastTimer = 0,
  cameraSession = null,
  restoreRequest = null;
const busy = new Set();
const native = () => window.OfflineBridgeAndroid || null;
const ios = () => isIOS(S);
const mac = () => /^(darwin|macos)$/i.test(String(S?.capabilities?.platform || S?.platform || ''));
const iosFiles = () => iosFilesAvailable(S, window);
const mobile = () =>
  ios() || String(S?.platform || S?.capabilities?.platform || '')
    .toLowerCase()
    .includes('android') || !!native();
const myname = () => S?.self?.name || S?.settings?.deviceName || 'This device';
let cachedPeers = [],
  cachedActivity = [],
  deviceNames = new Map();
const peers = () => cachedPeers;
const device = (id) => deviceNames.get(id) || { id, name: 'Device ' + shortId(id) };
function indexState(raw) {
  cachedPeers = array(raw.peers).filter((p) => p.trusted !== false);
  for (const id of previewFailures.keys())
    if (!array(raw.profiles).some((x) => x.id === id && x.enabled!==false)) previewFailures.delete(id);
  cachedActivity = activityRows(raw);
  // Trusted identity labels take precedence over unauthenticated discovery.
  deviceNames = new Map(
    [...array(raw.nearby), ...cachedPeers].filter((p) => p?.id).map((p) => [p.id, p]),
  );
}
const platformIcon = (d) =>
  /android|ios|iphone|ipad|phone|mobile/i.test(d?.platform || d?.type || '')
    ? 'phone'
    : /windows|desktop|linux|mac|darwin/i.test(d?.platform || d?.type || '')
      ? 'laptop'
      : 'device';
const incomingReq = () =>
  array(S?.pairRequests).filter(
    (r) =>
      String(r.status || 'pending').toLowerCase() === 'pending' &&
      !/out/i.test(r.direction || 'incoming'),
  );
const outboundReq = () => array(S?.pairRequests).filter((r) => /out/i.test(r.direction || ''));
const syncEntry = (t) => !!(t?.profile || t?.profileId || t?.orphan);
const needReview = () =>
  array(S?.offers).filter(
    (o) =>
      o.profile &&
      isDone(o.status) &&
      !o.applied &&
      o.syncReview === true &&
      (!o.auto || !!o.autoReviewReason),
  );
const pendingOffers = () =>
  array(S?.offers).filter((o) => String(o.status).toLowerCase() === 'pending' && !o.auto);
const actRows = () => cachedActivity;
const safeMessage = (e) =>
  e?.name === 'AbortError'
    ? 'Canceled.'
    : e?.message || String(e || 'The operation did not complete.');
const stamp = (x) => (x ? '<span class="micro">' + esc(when(x)) + '</span>' : '');
function toast(txt) {
  clearTimeout(toastTimer);
  toastBox.textContent = String(txt || '');
  toastTimer = setTimeout(() => {
    toastBox.textContent = '';
  }, 4800);
}
function err(msg) {
  const where = $('.form-error', panel);
  if (modal.open && where) {
    where.textContent = String(msg);
    where.scrollIntoView({ block: 'nearest' });
  } else {
    toast(msg);
  }
}
function good(msg) {
  if (msg) toast(msg);
}
function dataKey(el) {
  if (!el || !main.contains(el)) return null;
  if (el.id)
    return {
      id: el.id,
      start: typeof el.selectionStart === 'number' ? el.selectionStart : null,
      end: typeof el.selectionEnd === 'number' ? el.selectionEnd : null,
    };
  return el.dataset.action
    ? { a: el.dataset.action, i: el.dataset.id || '', p: el.dataset.path || '' }
    : null;
}
function restoreKey(k) {
  if (!k || modal.open) return;
  const a = k.id
    ? document.getElementById(k.id)
    : [...main.querySelectorAll('[data-action]')].find(
        (el) =>
          el.dataset.action === k.a &&
          (el.dataset.id || '') === k.i &&
          (el.dataset.path || '') === k.p,
      );
  if (a && !a.disabled) {
    a.focus({ preventScroll: true });
    if (k.start !== null && k.start !== undefined && typeof a.setSelectionRange === 'function')
      try {
        a.setSelectionRange(k.start, k.end);
      } catch {}
  }
}
const header = (eyebrow, title, lead, control = '') =>
  '<div class="intro"><div><div class="eyebrow">' +
  esc(eyebrow) +
  '</div><h1>' +
  esc(title) +
  '</h1><p class="lead">' +
  esc(lead) +
  '</p></div>' +
  control +
  '</div>';
const empt = (sym, title, body, actions = '') =>
  '<div class="list-empty"><div class="empty-icon">' +
  icon(sym) +
  '</div><h3>' +
  esc(title) +
  '</h3><p>' +
  esc(body) +
  '</p>' +
  (actions ? '<div class="actions">' + actions + '</div>' : '') +
  '</div>';
function renderNav() {
  $('#nav').innerHTML = Object.entries(views)
    .map(
      ([k, [title, i]]) =>
        '<button type="button" data-nav="' +
        k +
        '" aria-keyshortcuts="Control+Alt+' +
        { desk: '1', sync: '2', activity: '3' }[k] +
        '" ' +
        (current === k ? 'aria-current="page"' : '') +
        '>' +
        icon(i) +
        '<span>' +
        esc(title) +
        '</span></button>',
    )
    .join('');
}
function title() {
  document.title = 'OfflineBridge · ' + views[current][0];
}
function applyTheme() {
  const v = S?.settings?.theme;
  document.documentElement.dataset.theme = ['system', 'dark', 'light'].includes(v) ? v : 'system';
}
function navigate(v, { focus = true } = {}) {
  if (!Object.hasOwn(views, v)) return;
  current = v;
  if (v === 'activity') updateLedgerSearch();
  else pathSearch.stop();
  renderNav();
  title();
  render();
  if (focus) {
    window.scrollTo(0, 0);
    $('.shell')?.scrollTo(0, 0);
    main.focus({ preventScroll: true });
  }
}
function installNativeIcons() {
  for (const node of document.querySelectorAll('[data-ico]'))
    node.innerHTML = icon(node.dataset.ico);
}
function updateService() {
  serviceBox.innerHTML = lastError
    ? '<div class="note error"><strong>Local service unavailable.</strong> ' +
      esc(lastError) +
      ' ' +
      btn('Reconnect', 'refresh', 'text compact', 'refresh') +
      '</div>'
    : '';
}
function render() {
  if (quitting) {
    $('#settings').disabled = true;
    document.querySelectorAll('#nav button').forEach((x) => (x.disabled = true));
    main.innerHTML = empt(
      'check',
      'OfflineBridge has stopped',
      'You can close this window. Launch OfflineBridge again when you want to reconnect.',
    );
    return;
  }
  if (!S) {
    main.innerHTML = lastError
      ? empt(
          'network',
          'Workspace disconnected',
          'Reopen OfflineBridge from its launcher to establish a fresh local session.',
          btn('Try again', 'refresh', 'secondary', 'refresh'),
        )
      : '<p class="boot"><span class="loader"></span> Opening your local workspace…</p>';
    return;
  }
  const focus = dataKey(document.activeElement);
  applyTheme();
  main.innerHTML = current === 'desk' ? desk() : current === 'sync' ? syncPage() : activityPage();
  $('#footer-version').textContent =
    S.version || S.capabilities.version
      ? 'v' + String(S.version || S.capabilities.version).replace(/^v/, '')
      : '';
  if (!connected) {
    main.querySelectorAll('[data-action]').forEach((x) => {
      if (
        ![
          'refresh',
          'show-device',
          'pick-files',
          'pick-folder',
          'remove-file',
          'review-queue',
          'clear-files',
        ].includes(x.dataset.action)
      )
        x.disabled = true;
    });
  }
  restoreKey(focus);
}
const refreshQueue=new StateRefreshQueue(readFreshState,()=>quitting);
function refresh(force=false){return refreshQueue.request(force);}
async function readFreshState(force){
  const ctl = new AbortController();
  const timeout = setTimeout(() => ctl.abort(), 8000);
  try {
    const reuse = !force && connected && !!S;
    const known = reuse ? stateTag : '';
    const knownReceipts = reuse ? receiptTag : '';
    const result = await api.state(ctl.signal, known, knownReceipts);
    let changed = false;
    if (result.unchanged) {
      if (!known || !connected || !S || stateTag !== known || result.tag !== known || (knownReceipts && (receiptTag !== knownReceipts || result.receiptTag !== knownReceipts)))
        throw Error('The local service returned an unchanged state without its current snapshot. Reconnect.');
    } else {
      if (result.receiptsUnchanged && (!knownReceipts || !connected || !S || receiptTag !== knownReceipts || result.receiptTag !== knownReceipts))
        throw Error('The local service returned receipt metadata without its current snapshot. Reconnect.');
      const raw = normalizeState(result.receiptsUnchanged ? {...result.raw, offers:S.offers, transfers:S.transfers, history:S.history} : result.raw);
      const key = JSON.stringify([
        raw.self, raw.peers.map((p) => [p.id, p.name, p.address, p.online, p.trusted]),
        raw.nearby.map((p) => [p.id, p.name, p.address]), raw.pairRequests,
        result.receiptTag ? ['tag', result.receiptTag] : ['arrays', raw.offers, raw.transfers, raw.history],
        raw.profiles, raw.auto, raw.settings, raw.staged,
        raw.stagedCount, raw.stagedBytes, raw.stagedTruncated, raw.capabilities, raw.version,
      ]);
      changed = force || key !== digest || !connected;
      S = raw;
      if (changed) indexState(raw);
      digest = key;
      stateTag = result.tag;
      receiptTag = result.receiptTag;
    }
    connected = true;
    lastError = '';
    updateService();
    observedRates.update(cachedActivity);
    const rateKeys = observedRates.visibleKeys(),
      ratesChanged = rateKeys !== visibleRateKeys;
    visibleRateKeys = rateKeys;
    if (!selected || !peers().some((p) => p.id === selected))
      selected = peers().length === 1 ? peers()[0].id : '';
    if (current === 'activity') updateLedgerSearch(force && !!pathSearch.failed);
    if ((changed || ratesChanged) && !staging) {
      render();
    }
    if(modal.open)guardInactiveLinkDialog();
    if (modal.open && activeDialog === 'invite') updateInviteHint();
    if (modal.open && activeDialog === 'transfer') updateTransferDetails();
    if (modal.open && activeDialog === 'pair-wait') updatePairWait();
    if (modal.open && activeDialog === 'auto-policy') updateAutoStatus();
  } catch (e) {
    stateTag = '';
    receiptTag = '';
    connected = false;
    lastError = e.name === 'AbortError' ? 'The service took too long to respond.' : safeMessage(e);
    updateService();
    render();
  } finally {
    clearTimeout(timeout);
  }
}
function guardInactiveLinkDialog(){
 let id='';
 if(activeDialog==='auto-policy') id=$('#policy-form')?.dataset.id||'';
 else if(activeDialog==='preview') id=preview?.id||'';
 else if(activeDialog==='incoming-preview') id=preview?.profileId||'';
 else if(activeDialog==='restore') id=restoreRequest?.profileId||'';
 else if(['versions','versions-list','version-confirm'].includes(activeDialog)){
   const el=$('#version-form')||$('[data-action="versions"]',panel)||$('[data-action="version-repair"],[data-action="version-forget"]',panel);
   if(el&&el.dataset.localRecovery!=='true')id=el.dataset.id||'';
 }
 if(!id)return;
 if(array(S?.profiles).some(p=>p.id===id&&p.enabled!==false)){
   if(activeDialog==='incoming-preview'&&!incomingDestinationCurrent(preview?.destination,preview?.id)){
     preview=null;
     openDialog('incoming-error','Review the update again','<p class="note warning">The displayed folder link or receipt no longer matches the current local service. Nothing can be applied from the old review.</p>',{kicker:'Folder links / Received',foot:btn('Done','close','secondary')});
   }
   return;
 }
 preview=null;restoreRequest=null;
 openDialog('grant-disabled','Folder link disabled','<p class="note warning">This linked permission has ended. No linked comparison, policy change or linked version action remains available. Your local files and retained recovery versions are not removed.</p>',{kicker:'Folder links / Permission ended',foot:(S?.capabilities.localRecovery?btn('Recover versions from a folder','local-recovery','primary','clock'):'')+btn('Done','close','secondary')});
}
async function action(name, args = {}) {
  if (!connected) throw Error('Reconnect to the local service before making changes.');
  const key = name + ':' + (args.id || args.peerId || '');
  if (busy.has(key)) throw Error('That action is already in progress.');
  busy.add(key);
  try {
    return await api.action(name, args);
  } finally {
    busy.delete(key);
  }
}
function openDialog(
  kind,
  titleText,
  body,
  {kicker='OFFLINEBRIDGE',lead='',foot='',focus='',localScope=false,leadExact=false}={},
) {
  if (!localScope) releaseLocalRecovery();
  if (kind !== 'invitation-review') reviewedInvitation = null;
  if (!modal.open)
    returnFocus = triggerFocus || dataKey(document.activeElement) || document.activeElement;
  if (disposeStagePages) {
    disposeStagePages();
    disposeStagePages = null;
  }
  if (disposeVersionInventory) {
    disposeVersionInventory();
    disposeVersionInventory = null;
  }
  if (activeDialog !== kind || kind.endsWith('-loading')) {
    stopManifestLoad();
    if (kind !== 'transfer') resetDetail();
    if (kind !== 'offer') reviewedOffer = null;
  }
  if (activeDialog === 'camera' && kind !== 'camera') stopCamera();
  if (activeDialog === 'invite' && kind !== 'invite' && invite) releaseInvitation();
  activeDialog = kind;
  panel.innerHTML =
    '<div class="dialog-body"><div class="dialog-head"><div><div class="eyebrow">' +
    esc(kicker) +
    '</div><h2 id="dialog-title">' +
    esc(titleText) +
    '</h2></div>' +
    btn('', 'close', 'icon', 'x', 'aria-label="Close dialog"') +
    '</div>' +
    (lead?'<p '+(leadExact?exactPathAttrs(lead,'dialog-lead'):'class="dialog-lead"')+'>'+esc(lead)+'</p>':'') +
    body +
    '<div class="form-error" role="alert"></div>' +
    (foot ? '<div class="dialog-foot">' + foot + '</div>' : '') +
    '</div>';
  if (!modal.open) modal.showModal();
  modalScrollRegions.sync();
  const f = focus ? $(focus, panel) : $('#dialog-title', panel);
  if (f) {
    if (!f.hasAttribute('tabindex') && !/^(INPUT|BUTTON|SELECT|TEXTAREA)$/.test(f.tagName))
      f.tabIndex = -1;
    f.focus({ preventScroll: true });
  }
}
function closeDialog() {
  if (modal.open) modal.close();
}
modal.addEventListener('close', () => {
  releaseLocalRecovery();
  reviewedInvitation = null;
  if (disposeStagePages) {
    disposeStagePages();
    disposeStagePages = null;
  }
  if (disposeVersionInventory) {
    disposeVersionInventory();
    disposeVersionInventory = null;
  }
  stopCamera();
  if (activeDialog === 'invite' && invite) releaseInvitation();
  activeDialog = '';
  invite = null;
  preview = null;
  restoreRequest = null;
  archiveRequest = null;
  stopManifestLoad();
  resetDetail();
  reviewedOffer = null;
  panel.replaceChildren();
  if (returnFocus?.isConnected) returnFocus.focus?.({ preventScroll: true });
  else restoreKey(returnFocus);
  returnFocus = null;
  triggerFocus = null;
});
modal.addEventListener('click', (e) => {
  if (e.target !== modal) return;
  const b = modal.getBoundingClientRect();
  if (e.clientX < b.left || e.clientX > b.right || e.clientY < b.top || e.clientY > b.bottom)
    closeDialog();
});
function desk() {
  const n = peers().length;
  const art =
    '<picture><source media="(max-width:650px)" srcset="./line-mobile.svg"><img class="hero-art" src="./line.svg" alt="" aria-hidden="true"></picture>';
  const hero =
    '<section class="hero ' +
    (n ? 'paired' + (queue.length ? ' drafting' : '') : 'new') +
    '" aria-label="Private device pairing"><div class="hero-content"><div class="hero-kicker">Peer-to-peer · local only</div><h2>' +
    (n ? 'Your devices, linked.' : 'Open a private line.') +
    '</h2><p>' +
    (n
      ? esc(plural(n, 'trusted device')) +
        ' paired. Send files directly, or compare a linked folder.'
      : 'Pair your phone or computer on the same Wi-Fi or hotspot. No cloud relay needed.') +
    '</p><div class="actions">' +
    (n
      ? btn('Choose files', 'pick-files', 'light', 'send') +
        btn('Pair another device', 'pair-options', 'hero-ghost', 'plus')
      : btn('Pair a device', 'show-invite', 'light', 'plus') +
        btn('Use an invitation', 'join', 'hero-ghost', 'qr')) +
    '</div></div>' +
    art +
    '</section>';
  return (
    header(
      'Workspace / 01',
      'Transfer desk',
      'A private workspace for files moving between your devices.',
      badge(connected ? 'Local service ready' : 'Disconnected', connected ? 'good' : 'wait', true),
    ) +
    androidShareBanner() +
    requestsPanel() +
    outboundPanel() +
    hero +
    '<div class="cols">' +
    sendPanel() +
    devicePanel() +
    '</div>' +
    activePanel()
  );
}
function androidShareBanner() {
  if (
    typeof native()?.sharedStatus !== 'function' ||
    !Number.isInteger(androidStatus.share?.count) ||
    androidStatus.share.count < 1
  )
    return '';
  return (
    '<section class="pending-box" aria-label="Android share draft"><h2>' +
    esc(plural(androidStatus.share.count, 'file')) +
    ' offered from Android</h2><p>Review the offered files before adding them to a draft. Nothing is sent until you choose a trusted device and press Send offer.</p><div class="actions">' +
    btn('Review shared files…', 'pick-files', 'primary compact', 'file') +
    (typeof native().discardShared === 'function'
      ? btn('Dismiss', 'android-method', 'text compact', 'x', idAttr('discardShared'))
      : '') +
    '</div></section>'
  );
}
function requestsPanel() {
  const req = incomingReq(),
    off = pendingOffers(),
    updates = needReview();
  if (!req.length && !off.length && !updates.length) return '';
  const one = (r, isPair) =>
    '<div class="offer-row"><span class="avatar">' +
    icon(isPair ? 'link' : 'receive') +
    '</span><div class="row-copy"><span class="row-title">' +
    esc(
      isPair
        ? (r.name || shortId(r.id)) + ' wants to pair'
        : device(r.peerId).name + ' wants to send files',
    ) +
    '</span><span class="row-desc">' +
    esc(
      isPair
        ? 'Review the device fingerprint before trusting it.'
        : plural(fileCount(r), 'file') + ' · ' + bytes(progress(r).size),
    ) +
    '</span></div><div class="actions">' +
    btn(
      'Review',
      isPair ? 'review-pair' : 'review-offer',
      'primary compact',
      'review',
      idAttr(r.id),
    ) +
    '</div></div>';
  return (
    '<section class="pending-box" aria-label="Incoming requests"><h2>' +
    plural(req.length + off.length + updates.length, 'request') +
    ' to review</h2>' +
    req.map((r) => one(r, true)).join('') +
    off.map((o) => one(o, false)).join('') +
    updates
      .map(
        (o) =>
          '<div class="offer-row"><span class="avatar">' +
          icon('sync') +
          '</span><div class="row-copy"><b class="row-title">Folder update: ' +
          esc(o.profile) +
          '</b><span class="row-desc">Downloaded and verified. Review the destination before applying.</span></div>' +
          btn('Review update', 'review-incoming', 'primary compact', 'review', idAttr(o.id)) +
          '</div>',
      )
      .join('') +
    '</section>'
  );
}
function sendPanel() {
  const q = queue;
  const sender = peers();
  const drop =
    '<div id="drop" class="drop"><div class="drop-symbol">' +
    icon('upload') +
    '</div><h3>' +
    esc(q.length ? 'Add more files' : 'Choose files to send') +
    '</h3><p class="micro">Drop files here, or choose from this device.</p><div class="actions">' +
    btn('Browse files', 'pick-files', 'secondary compact', 'file') +
    (mobile() ? '' : btn('Choose folder', 'pick-folder', 'text compact', 'folder')) +
    '</div></div>';
  const qlist = q.length
    ? '<div class="selection-summary"><span class="avatar mine">' +
      icon('file') +
      '</span><div class="row-copy"><strong '+(q.length===1?exactPathAttrs(q[0].path,'row-title'):'class="row-title"')+'>' +
      esc(q.length === 1 ? q[0].path : plural(q.length, 'selected file')) +
      '</strong><span class="row-desc">' +
      esc(bytes(q.reduce((n, x) => n + x.file.size, 0))) +
      ' · only on this device</span></div>' +
      btn('Review', 'review-queue', 'secondary compact', 'review', staging ? 'disabled' : '') +
      '</div>'
    : '';
  const addMore = q.length
    ? '<div class="actions queue-tools">' +
      btn('Add files', 'pick-files', 'text compact', 'plus', staging ? 'disabled' : '') +
      (mobile()
        ? ''
        : btn('Add folder', 'pick-folder', 'text compact', 'folder', staging ? 'disabled' : '')) +
      btn('Clear', 'clear-files', 'text compact', 'x', staging ? 'disabled' : '') +
      '</div>'
    : '';
  let submit = '';
  if (q.length) {
    submit =
      '<div class="send-controls"><label class="field" for="recipient">Send to<select id="recipient" ' +
      (!sender.length || staging ? 'disabled' : '') +
      '><option value="">' +
      (sender.length ? 'Choose a trusted device' : 'No trusted device yet') +
      '</option>' +
      sender
        .map(
          (p) =>
            '<option value="' +
            esc(p.id) +
            '" ' +
            (p.id === selected ? 'selected' : '') +
            '>' +
            esc(p.name || shortId(p.id)) +
            '</option>',
        )
        .join('') +
      '</select></label>' +
      btn(
        staging ? 'Preparing…' : 'Send offer',
        'send',
        'primary',
        'send',
        !selected || staging ? 'disabled' : '',
      ) +
      '</div>';
    if (!sender.length)
      submit +=
        '<p class="drop-foot">' +
        icon('link') +
        'Pair a device first. Your selection stays here.</p>';
  }
  if (staging)
    submit +=
      '<div class="spread"><p id="stage-progress" aria-live="polite" class="micro">' +
      esc(stagePosition) +
      '</p>' +
      btn('Stop preparing', 'stop-stage', 'text compact', '', submittingOffer ? 'disabled' : '') +
      '</div>';
  return (
    '<section class="panel"><div class="panel-body"><div class="panel-heading"><div><h2>Send files</h2><p>Make an offer. The receiver chooses whether to accept.</p></div><span class="section-index">01 / SEND</span></div>' +
    (q.length ? '' : drop) +
    qlist +
    submit +
    addMore +
    (!q.length
      ? '<p class="drop-foot">' + icon('lock') + 'Nothing is shared until you send.</p>'
      : '') +
    '</div></section>'
  );
}
function reviewQueue() {
  if (staging || !queue.length) return;
  openDialog('queue', 'Selected files', '<div id="selection-manifest"></div>', {
    kicker: 'Transfer desk / Draft',
    lead: 'These files are only selected on this device. Expand a file to see its path or remove it from the draft.',
    foot: btn('Done', 'close', 'primary', 'check'),
  });
  mountFiles(
    $('#selection-manifest'),
    queue.map((x) => ({ path: x.path, size: x.file.size })),
    {},
    {
      label: 'Selected files',
      onRemove: (f) => {
        if (staging) return false;
        queue = queue.filter((x) => x.path !== f.path);
        render();
        if (!queue.length) closeDialog();
        good('Removed ' + f.path + ' from selection.');
        return true;
      },
    },
  );
}
function devicePanel() {
  const trust = peers();
  const lookup = new Set([S.self.id, ...trust.map((p) => p.id)]);
  const near = array(S.nearby).filter((p) => p?.id && !lookup.has(p.id));
  const me =
    '<div class="device-row"><span class="avatar mine">' +
    icon(mobile() ? 'phone' : 'laptop') +
    '</span><div class="row-copy"><span class="row-title">' +
    esc(myname()) +
    '</span><span class="row-desc">This device' +
    (S.self.address ? ' · ' + esc(S.self.address) : '') +
    '</span></div>' +
    btn('', 'self', 'icon compact', 'info', 'aria-label="View this device identity"') +
    '</div>';
  const row = (p, trusted) =>
    '<div class="device-row"><span class="avatar">' +
    icon(platformIcon(p)) +
    '</span><div class="row-copy"><span class="row-title">' +
    esc(p.name || shortId(p.id)) +
    '</span><span class="row-desc">' +
    esc(
      trusted
        ? p.online === true
          ? 'Trusted · recently reachable'
          : p.online === false
            ? 'Trusted · not recently seen'
            : 'Trusted device'
        : 'Nearby · not paired',
    ) +
    '</span></div>' +
    btn(
      '',
      trusted ? 'show-device' : 'join-near',
      'icon compact',
      trusted ? 'more' : 'link',
      idAttr(p.id) +
        ' aria-label="' +
        esc((trusted ? 'Manage ' : 'Pair ') + (p.name || 'device')) +
        '"',
    ) +
    '</div>';
  return (
    '<section class="panel"><div class="panel-body"><div class="panel-heading"><div><h2>Devices</h2><p>Only trusted peers can exchange files.</p></div><span class="count" aria-label="' +
    esc(plural(trust.length, 'trusted device')) +
    '">' +
    trust.length +
    '</span></div>' +
    me +
    (trust.length
      ? '<div class="device-group">Trusted peers</div>' + trust.map((p) => row(p, true)).join('')
      : '') +
    (near.length
      ? '<div class="device-group">Nearby · unverified</div>' +
        near.map((p) => row(p, false)).join('')
      : '') +
    (!trust.length && !near.length
      ? '<p class="empty-inline">No peers here yet. Pair by invitation even if nearby discovery is unavailable.</p>'
      : '') +
    '</div></section>'
  );
}
function transferRow(t) {
  const ins = direction(t) === 'incoming';
  const f = array(t.files);
  const count = fileCount(t);
  const title =
    count === 1 && f[0]
      ? f[0].path || f[0].name
      : count
        ? plural(count, 'file')
        : t.name || 'File transfer';
  const pg = progress(t);
  const active = !isClosed(t.status);
  const stat = statusText(t.status);
  const rate = active ? observedRates.text(t) : '';
  const klass = isDone(t.status)
    ? 'good'
    : /fail|error/i.test(t.status)
      ? 'bad'
      : active
        ? 'wait'
        : 'neutral';
  return (
    '<div class="log-row"><span class="avatar">' +
    icon(ins ? 'receive' : 'send') +
    '</span><div class="row-copy"><span '+(fileCount(t)===1?exactPathAttrs(title,'row-title'):'class="row-title"')+'>' +
    esc(title) +
    '</span><span class="row-desc">' +
    esc((ins ? 'From ' : 'To ') + (device(t.peerId).name || shortId(t.peerId))) +
    ' · ' +
    esc(bytes(pg.size)) +
    (when(t.updatedAt || t.createdAt) ? ' · ' + esc(when(t.updatedAt || t.createdAt)) : '') +
    '</span>' +
    (active && pg.size
      ? '<progress class="progress" max="100" value="' +
        pg.percent +
        '" aria-label="Transfer progress"></progress><span class="micro">' +
        esc(bytes(pg.done) + ' / ' + bytes(pg.size) + (rate ? ' · ' + rate : '')) +
        '</span>'
      : '') +
    (t.error ? '<p class="micro wrap">' + esc(t.error) + '</p>' : '') +
    '</div><div class="actions">' +
    (t.auto ? badge('Auto sync', 'neutral') : '') +
    badge(stat, klass) +
    btn(
      '',
      'detail-transfer',
      'icon compact',
      'chevron',
      idAttr(t.id) +
        ' data-direction="' +
        direction(t) +
        '" aria-label="View details for ' +
        esc(title) +
        '"',
    ) +
    '</div></div>'
  );
}
function activePanel() {
  const list = actRows().filter((t) => !isClosed(t.status) && t.status !== 'pending');
  return list.length
    ? '<section class="panel stack"><div class="panel-body"><div class="panel-heading"><div><h2>In progress</h2></div>' +
        btn('Activity', 'view-activity', 'text compact', 'right') +
        '</div>' +
        list.slice(0, 4).map(transferRow).join('') +
        '</div></section>'
    : '';
}
function updateLedgerSearch(force = false) {
  pathSearch.update(ledgerQuery, actRows(), S?.capabilities?.compactState === true, force);
}
function activityPage() {
  const all = actRows();
  const term = ledgerQuery.trim().toLocaleLowerCase();
  const match = (t) =>
    !term ||
    [device(t.peerId).name, statusText(t.status), direction(t)].some((v) =>
      String(v || '')
        .toLocaleLowerCase()
        .includes(term),
    ) ||
    pathSearch.includes(t, term) ||
    array(t.files).some((f) =>
      String(f.path || f.name || '')
        .toLocaleLowerCase()
        .includes(term),
    );
  const a = all.filter(
    (t) =>
      (filter === 'all' ||
        (filter === 'active'
          ? !isClosed(t.status)
          : filter === 'finished'
            ? isDone(t.status)
            : isClosed(t.status) && !isDone(t.status))) &&
      match(t),
  );
  const pageSize = 30,
    pages = Math.max(1, Math.ceil(a.length / pageSize));
  ledgerPage = Math.min(Math.max(0, ledgerPage), pages - 1);
  const filters =
    '<div class="ledger-tools"><div class="filters" aria-label="Filter transfer activity">' +
    [
      ['all', 'All'],
      ['active', 'Active'],
      ['finished', 'Completed'],
      ['other', 'Stopped'],
    ]
      .map(
        ([k, n]) =>
          '<button type="button" class="filter" data-action="filter" data-id="' +
          k +
          '" aria-pressed="' +
          (filter === k) +
          '">' +
          n +
          '</button>',
      )
      .join('') +
    '</div><label class="field ledger-search">' +
    (all.length
      ? '<span class="visually-hidden">Find a transfer</span><input id="ledger-search" type="search" value="' +
        esc(ledgerQuery) +
        '" maxlength="180" placeholder="Find file, device or status" autocomplete="off">'
      : '') +
    '</label></div>';
  const rows = a.length
    ? a
        .slice(ledgerPage * pageSize, (ledgerPage + 1) * pageSize)
        .map(transferRow)
        .join('')
    : empt(
        'activity',
        all.length ? 'Nothing in this view' : 'No transfers yet',
        all.length
          ? 'Change the search or choose another filter.'
          : 'When you send or receive files, the status and verified result will appear here.',
        !all.length ? btn('Open transfer desk', 'view-desk', 'secondary', 'right') : '',
      );
  const pagesUI =
    pages > 1
      ? '<div class="spread section-gap">' +
        btn('Previous', 'ledger-prev', 'secondary compact', '', ledgerPage ? '' : 'disabled') +
        '<span class="micro">Page ' +
        (ledgerPage + 1) +
        ' of ' +
        pages +
        ' · ' +
        a.length +
        ' entries</span>' +
        btn(
          'Next',
          'ledger-next',
          'secondary compact',
          '',
          ledgerPage + 1 < pages ? '' : 'disabled',
        ) +
        '</div>'
      : '';
  return (
    header(
      'Workspace / 03',
      'Activity',
      'Follow transfers from the first offer to the last verified byte.',
      btn('Refresh', 'refresh', 'secondary', 'refresh'),
    ) +
    '<section class="panel"><div class="panel-body"><h2>Transfer ledger</h2>' +
    filters +
    (pathSearch.pending
      ? '<p class="micro" role="status">Searching complete local manifests…</p>'
      : '') +
    (pathSearch.failed
      ? '<p class="note warning" role="status">' + esc(pathSearch.failed) + '</p>'
      : '') +
    (pathSearch.pending && !a.length ? '' : rows) +
    pagesUI +
    (all.some(
      (t) =>
        direction(t) === 'outgoing' && ['completed', 'cancelled', 'rejected'].includes(t.status),
    )
      ? '<details class="section-gap"><summary>Manage outgoing history</summary><p>Remove finished send records after their temporary copies are cleared. Incoming history and files on disk are not removed.</p>' +
        btn('Clear finished send history…', 'confirm-clear-history', 'secondary compact', 'trash') +
        '</details>'
      : '') +
    '</div></section>' +
    androidExport() +
    iosInbox() +
    desktopInbox()
  );
}
function androidExport() {
  return typeof native()?.exportInbox === 'function'
    ? '<section class="panel stack"><div class="panel-body spread"><div class="row-copy"><h3>Save received files</h3><p class="row-desc">Copy your app inbox into a folder you choose.</p></div>' +
        btn('Save to folder…', 'android-export', 'secondary', 'folder') +
        '</div></section>'
    : '';
}
function iosInbox() {
  return iosFiles()
    ? '<section class="panel stack"><div class="panel-body spread"><div class="row-copy"><h3>Received files</h3><p class="row-desc">Review and export copies from the private inbox using Files.</p></div>' +
      btn('Open inbox in app…', 'ios-files', 'secondary', 'folder', idAttr('inbox')) + '</div></section>'
    : '';
}
function iosSync() {
  if (!iosFiles() || S?.capabilities?.iosMirror !== true) return '';
  return '<section class="panel stack"><div class="panel-body"><div class="eyebrow">iOS / local storage</div><div class="panel-heading"><div><h2>Private sync workspace</h2><p>Import selected files into OfflineBridge, compare with your trusted peer, and export verified copies. Original Files documents are not watched or overwritten.</p></div></div><div class="actions">' +
    btn('Import files…', 'ios-files', 'secondary compact', 'receive', idAttr('import')) +
    btn('Open workspace…', 'ios-files', 'secondary compact', 'folder', idAttr('workspace')) +
    '</div><p class="micro">Keep OfflineBridge open while comparing or transferring. iOS may suspend networking when you leave the app.</p></div></section>';
}
function syncPage() {
  const profiles = array(S.profiles);
  const enabled = S.capabilities.folderSync !== false;
  const hasPeers = peers().length > 0;
  const safeCount = profiles.filter(
    (p) => p.enabled !== false && modeOf(p.autoMode) === 'safe',
  ).length;
  const reviewCount = profiles.filter(
    (p) => p.enabled !== false && modeOf(p.autoMode) === 'review',
  ).length;
  const policyHeadline = safeCount
    ? 'Safe changes can run automatically.'
    : reviewCount
      ? 'Compare in the background. Review before writing.'
      : 'Preview first. Apply second.';
  const policyLead = safeCount
    ? plural(safeCount, 'link') +
      ' set to Safe on this device. Both devices must consent; conflicts and deletions stay manual.'
    : reviewCount
      ? 'Review-only links compare while the app runs. No files move until you approve the resulting plan.'
      : 'A link is an explicit sharing grant for one folder and one trusted device. Review changes and conflicts before continuing.';

  const row = (p) =>
    '<div class="profile-row"><span class="avatar">' +
    icon('sync') +
    '</span><div class="row-copy"><span class="row-title">' +
    esc(p.name || 'Folder link') +
    '</span><span class="row-desc">' +
    esc(device(p.peerId).name)+' · <span '+exactPathAttrs(p.root||'App workspace')+'>'+esc(p.root||'App workspace')+'</span></span><span class="micro profile-meta">' +
    esc(
      p.enabled===false ? 'Link disabled · recreate matching links to reauthorize' : when(p.lastSync)
        ? 'Last applied ' + when(p.lastSync)
        : p.remoteGrantId
          ? 'Folder identity matched · no completed sync yet'
          : 'Not linked yet · preview once on either device',
    ) +
    '</span>' +
    (S.capabilities.folderExclusions
      ? '<span class="micro profile-meta">' + esc(exclusionCount(p)) + '</span>'
      : '') +
    (previewFailures.has(p.id)
      ? '<span class="profile-warning">' + badge('Comparison limit reached', 'wait') + '</span>'
      : '') +
    (p.enabled!==false && S.auto?.[p.id]?.manual > 0 && modeOf(p.autoMode) !== 'off'
      ? '<span class="profile-warning">' +
        badge(plural(S.auto[p.id].manual, 'change') + ' for review', 'wait') +
        '</span>'
      : '') +
    '</div><div class="actions">' +
    btn(
      'Preview',
      'preview-sync',
      'secondary compact',
      'review',
      idAttr(p.id) + (p.enabled === false ? ' disabled' : ''),
    ) +
    (S.capabilities.backgroundSync && p.enabled!==false
      ? btn(
          'Policy: ' + autoModes[modeOf(p.autoMode)][0],
          'auto-policy',
          'text compact',
          'sliders',
          idAttr(p.id),
        )
      : '') +
    (previewFailures.has(p.id)
      ? btn('Review limit', 'review-preview-limit', 'text compact', 'info', idAttr(p.id))
      : '') +
    (S.capabilities.folderExclusions
      ? btn('Scope', 'profile-scope', 'text compact', 'shield', idAttr(p.id))
      : '') +
    (p.enabled!==false?btn('Versions','versions','text compact','clock',idAttr(p.id)):'')+
    btn(
      '',
      'remove-profile',
      'icon compact',
      'trash',
      idAttr(p.id) + ' aria-label="Remove ' + esc(p.name || 'folder link') + '"',
    ) +
    '</div></div>';
  return (
    header(
      'Workspace / 02',
      'Folder links',
      'Compare selected folders and control how changes are applied.',
      btn('New link', 'new-profile', 'primary', 'plus', enabled ? '' : 'disabled'),
    ) +
    '<div class="sync-how"><span class="avatar mine">' +
    icon('shield') +
    '</span><div><h3>' +
    esc(policyHeadline) +
    '</h3><p>' +
    esc(policyLead) +
    '</p></div></div><section class="panel"><div class="panel-body"><div class="panel-heading"><div><h2>Your folder links</h2><p>Link matching folders on both devices.</p></div><span class="count">' +
    profiles.length +
    '</span></div>' +
    (profiles.length
      ? profiles.map(row).join('')
      : empt(
          'sync',
          enabled ? 'No linked folders yet' : 'Folder links unavailable',
          enabled
            ? hasPeers
              ? 'Choose a trusted peer and a folder to compare. Files outside that folder are not included.'
              : 'First pair a device. Then choose the folders you want to keep in step.'
            : 'This build does not expose folder synchronization.',
          enabled
            ? hasPeers
              ? btn('Create a folder link', 'new-profile', 'secondary', 'plus')
              : btn('Pair a device', 'show-invite', 'secondary', 'link')
            : '',
        )) +
    '</div></section>' +
    syncReviewPanel() +
    localRecoverySection() +
    androidSync() +
    iosSync()
  );
}
function autoPolicyDialog(id) {
  if (!S?.capabilities.backgroundSync)
    throw Error('Background folder checks are not available in this build.');
  const model = policy(S, id);
  if (!model) throw Error('This folder link no longer exists.');
  if(model.p.enabled===false)throw Error('This folder link is disabled. Recreate matching links to authorize future synchronization.');
  openDialog('auto-policy', 'Background policy', policyForm(model, ios() ? 'ios' : mobile()), {
    kicker: 'Folder links / ' + model.p.name,
    lead:
      'Choose a policy for this folder and ' +
      device(model.p.peerId).name +
      '. Manual is the default; you can turn automatic checks off at any time.',
  });
  updateAutoForm();
  refresh(true);
}
function updateAutoForm() {
  const f = $('#policy-form'),
    warning = $('#auto-warning');
  if (!f || !warning) return;
  const safe = $('input[name=auto-mode]:checked', f)?.value === 'safe';
  warning.hidden = !safe;
  const c = $('#auto-consent', f);
  c.required = safe;
  $('button[type=submit]', f).disabled = safe && !c.checked;
}
function updateAutoStatus() {
  const f = $('#policy-form'),
    el = $('#policy-status');
  if (!f || !el) return;
  const m = policy(S, f.dataset.id);
  const content = m
    ? autoStatusBlock(m)
    : '<p class="note warning">This folder link is no longer available.</p>';
  if (el.innerHTML !== content) el.innerHTML = content;
  const opt = $('input[value=safe]', f),
    hint = $('[data-safe-description]', f);
  if (opt && m) opt.disabled = !m.p.remoteGrantId;
  if (hint && m)
    hint.textContent =
      autoModes.safe[1] +
      (!m.p.remoteGrantId
        ? ' First create matching links and preview once to verify their folder identities.'
        : '');
}
async function setAutoPolicy(f) {
  if (!S?.capabilities.backgroundSync) throw Error('Background folder checks are unavailable.');
  const autoMode = $('input[name=auto-mode]:checked', f)?.value;
  if (!Object.hasOwn(autoModes, autoMode)) throw Error('Select a folder policy.');
  const confirmed = $('#auto-consent', f)?.checked === true;
  if (autoMode === 'safe' && !confirmed)
    throw Error('Read and confirm the scope of automatic changes first.');
  await action('setAutoMode', {
    profileId: f.dataset.id,
    autoMode,
    confirmAuto: autoMode === 'safe' && confirmed,
  });
  closeDialog();
  await refresh(true);
  good('Saved folder policy: ' + autoModes[autoMode][0] + '.');
}
function androidSync() {
  const a = native();
  if (
    !a ||
    !['chooseSyncFolder', 'syncFolderStatus', 'importSyncFolder', 'exportSyncFolder'].some(
      (k) => typeof a[k] === 'function',
    )
  )
    return '';
  const f = androidStatus.folder;
  const button = (m, label, ic, kind = 'secondary compact', disabled = false) =>
    typeof a[m] === 'function'
      ? btn(label, 'android-method', kind, ic, idAttr(m) + (disabled ? ' disabled' : ''))
      : '';
  const blocked = f?.granted !== true;
  return (
    '<section class="panel stack"><div class="panel-body"><div class="eyebrow">Android / local storage</div><div class="panel-heading"><div><h2>Phone folder access</h2><p>One Android folder, one private working copy. Your system folder is never automatically watched or overwritten.</p></div></div>' +
    '<div class="native-grant"><div class="row-copy"><strong class="row-title">' +
    esc(folderLabel(f)) +
    '</strong><span class="row-desc">' +
    esc(
      f?.linked
        ? f?.granted
          ? 'Only the original folder selected in Android is authorized.'
          : 'Select the original folder again to restore access. Existing private copies are retained.'
        : 'Choose a local folder in Android when you want to import or save copies.',
    ) +
    '</span></div>' +
    button(
      'chooseSyncFolder',
      f?.linked
        ? f.granted
          ? 'Check folder access…'
          : 'Reauthorize original folder…'
        : 'Choose Android folder…',
      'folder',
    ) +
    '</div>' +
    '<ol class="mirror-steps"><li><strong>Import before comparing</strong><p>Copy the selected folder into the private workspace. A changed source can update an unchanged private copy; replaced private versions are retained. Independently changed copies are preserved.</p>' +
    button('importSyncFolder', 'Import folder…', 'receive', 'secondary compact', blocked) +
    '</li>' +
    '<li><strong>Compare and review</strong><p>Use a folder link above. Transfers and reviewed changes update the private workspace, not your phone folder.</p></li>' +
    '<li><strong>Save verified copies</strong><p>Export the workspace to your chosen folder. Identical files are skipped; differing versions are saved separately.</p>' +
    button('exportSyncFolder', 'Save to phone folder…', 'send', 'secondary compact', blocked) +
    '</li></ol>' +
    '<div class="actions">' +
    (f?.historyAvailable
      ? button(
          'exportMirrorHistory',
          'Save previous mirror versions…',
          'clock',
          'secondary compact',
        )
      : '') +
    button('syncFolderStatus', 'Refresh access status', 'refresh', 'text compact') +
    (f?.granted ? button('forgetSyncFolder', 'Revoke folder access…', 'x', 'text compact') : '') +
    '</div></div></section>'
  );
}

async function makeInvitation() {
  const requestedAddress = $('#invite-address')?.value || '';
  openDialog(
    'invite',
    'Invite a device',
    '<p class="boot"><span class="loader"></span> Creating a one-use invitation…</p>',
    { kicker: 'Pairing / Step 1' },
  );
  try {
    const address = requestedAddress;
    await pendingInviteCancel;
    const r = await action('createInvite', address ? { address } : {});
    if (!modal.open || activeDialog !== 'invite') {
      if (S?.capabilities?.cancelInvite !== false)
        pendingInviteCancel = api.action('cancelInvite').catch(() => {});
      return;
    }
    invite = r.invitation || r;
    if (!invite?.device || !invite.token)
      throw Error('The service did not return a complete invitation.');
    const payload = qrPayload(invite);
    const expires = when(invite.expiresAt);
    openDialog(
      'invite',
      'Invite a device',
      '<div id="qr-code" class="qr-box" aria-label="One-time device pairing QR code"></div><p class="micro" id="invite-expiry">' +
        esc(expires ? 'One-use invitation · expires ' + expires : 'One-use invitation') +
        '</p>' +
        inviteAddressPicker(invite) +
        '<div id="pair-request-hint" aria-live="polite"></div><details class="invite-details"><summary>Copy the invitation instead</summary><p>Paste this only into OfflineBridge on the device you want to pair.</p><textarea readonly class="code-field" id="invite-payload" aria-label="One-time pairing invitation" spellcheck="false">' +
        esc(payload) +
        '</textarea>' +
        btn('Copy invitation', 'copy-invite', 'secondary compact', 'copy') +
        '</details>',
      {
        kicker: 'Pairing / Step 1',
        lead: 'On your other device, choose “Use an invitation” and scan this code or paste the invitation. Both devices must share a network.',
        foot:
          btn('New invitation', 'show-invite', 'text', 'refresh') +
          btn('Close invitation', 'close', 'primary', 'x'),
      },
    );
    await drawQR(payload);
    updateInviteHint();
  } catch (e) {
    if (activeDialog === 'invite')
      openDialog(
        'invite',
        'Couldn’t create an invitation',
        '<p class="note error">' + esc(safeMessage(e)) + '</p>',
        {
          kicker: 'Pairing',
          lead: 'Make sure this device has a usable local address. You can pair on Wi-Fi or on a personal hotspot without internet.',
          foot: btn('Try again', 'show-invite', 'primary', 'refresh'),
        },
      );
  }
}
async function drawQR(payload) {
  const el = $('#qr-code', panel);
  if (!el) return;
  try {
    const { default: QR } = await import('./vendor/qrcode.mjs');
    if (!el.isConnected) return;
    const q = QR(0, 'M');
    q.addData(payload, 'Byte');
    q.make();
    const n = q.getModuleCount();
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 ' + (n + 8) + ' ' + (n + 8));
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', 'Pair with ' + myname());
    const bg = document.createElementNS(ns, 'rect');
    bg.setAttribute('width', '100%');
    bg.setAttribute('height', '100%');
    bg.setAttribute('fill', '#fff');
    svg.append(bg);
    const p = document.createElementNS(ns, 'path');
    let d = '';
    for (let y = 0; y < n; y++) {
      for (let x = 0; x < n; x++) {
        if (!q.isDark(y, x)) continue;
        const start = x;
        while (x + 1 < n && q.isDark(y, x + 1)) x++;
        d += 'M' + (start + 4) + ' ' + (y + 4) + 'h' + (x - start + 1) + 'v1H' + (start + 4) + 'z';
      }
    }
    p.setAttribute('d', d);
    p.setAttribute('fill', '#111');
    svg.append(p);
    el.replaceChildren(svg);
  } catch {
    el.replaceChildren(document.createTextNode('QR unavailable. Copy the invitation below.'));
    el.className = 'note';
  }
}
function updateInviteHint() {
  const el = $('#pair-request-hint');
  if (!el) return;
  const r = incomingReq()[0];
  if (r) {
    el.innerHTML =
      '<div class="note"><strong>' +
      esc(r.name || 'A device') +
      ' is requesting approval.</strong> ' +
      btn('Review request', 'review-pair', 'secondary compact', 'review', idAttr(r.id)) +
      '</div>';
  } else if (invite?.expiresAt && Date.parse(invite.expiresAt) <= Date.now())
    el.innerHTML =
      '<div class="note warning">This invitation has expired. Generate a new one to continue.</div>';
  else el.replaceChildren();
}
function joinDialog(context) {
  const hint = context
    ? '<p class="note"><strong>' +
      esc(context.name || 'Nearby device') +
      '</strong> was discovered, but is not trusted. Get a fresh invitation directly from that device.</p>'
    : '';
  openDialog(
    'join',
    'Use an invitation',
    hint +
      '<form id="join-form" class="form-stack"><label class="field">Invitation<textarea id="join-payload" class="code-field" required maxlength="4096" placeholder="Paste the full OfflineBridge invitation" autocomplete="off" spellcheck="false"></textarea><small>Do not paste web links or passwords.</small></label><div class="actions">' +
      btn('Read a QR image…', 'read-qr', 'secondary', 'image') +
      (mobile()
        ? androidStatus.camera?.available === true
          ? btn('Take a QR photo…', 'capture-qr', 'secondary', 'camera')
          : ''
        : !mac() && navigator.mediaDevices?.getUserMedia
          ? btn('Scan with camera…', 'camera', 'secondary', 'camera')
          : '') +
      '</div><button type="submit" class="btn primary">' +
      icon('link') +
      'Review invitation</button></form>',
    {
      kicker: 'Pairing / Step 1',
      lead: 'Ask the other device to choose “Pair a device.” Paste or scan its one-time invitation, then review its identity here before sending any request.',
      focus: '#join-payload',
    },
  );
}
function updatePairWait() {
  const el = $('#pair-wait-live');
  if (!el) return;
  const trusted = peers().some((p) => p.id === el.dataset.id),
    req = outboundReq().find((x) => x.id === el.dataset.id);
  el.textContent = trusted
    ? 'Pairing complete. This device is now trusted.'
    : req?.status === 'failed'
      ? 'Could not pair. Check the local address, network and invitation expiry.'
      : req?.status === 'rejected'
        ? 'The other device declined the request.'
        : 'Waiting for approval on the inviting device…';
  const retry = $('#pair-wait-retry');
  if (retry) retry.hidden = !(req && ['failed', 'rejected'].includes(req.status));
}
async function inspectInvitation(form) {
  reviewedInvitation = null;
  const raw = rawInvitationText($('#join-payload', form).value);
  const result = await action('inspectInvitation', { invitation: raw });
  if (!modal.open || activeDialog !== 'join' || !form.isConnected) return;
  if ($('#join-payload', form).value !== raw)
    throw Error('Invitation text changed. Review the current text again.');
  const inv = reviewedCanonicalInvitation(result?.invitation);
  if (inv.device.id === S.self.id)
    throw Error('This is your own invitation. Open it on the other device.');
  openDialog('invitation-review', 'Review inviting device', invitationReviewMarkup(inv), {
    kicker: 'Pairing / Step 2',
    lead: 'Check the full fingerprint against the inviting device. Nothing has been sent to that device yet.',
    foot:
      btn('Use another invitation', 'join', 'secondary', 'link') + btn('Cancel', 'close', 'text'),
  });
  reviewedInvitation = inv;
}
async function requestPair(form) {
  const inv = reviewedInvitation;
  if (
    !inv ||
    activeDialog !== 'invitation-review' ||
    !$('#confirm-inviter-fingerprint', form)?.checked
  )
    throw Error('Review the inviting device and confirm its fingerprint first.');
  assertInvitationCurrent(inv);
  const old = outboundReq().find((x) => x.id === inv.device.id);
  // A new user-submitted invitation for the same identity supersedes a terminal
  // failed/declined request, not a live attempt or an existing trust decision.
  if (old && ['failed', 'rejected'].includes(old.status))
    await action('rejectPair', { id: old.id });
  else if (old)
    throw Error(
      'A request for this device is already pending. Check the Transfer desk, or cancel that request before starting another.',
    );
  if (
    !modal.open ||
    !form.isConnected ||
    reviewedInvitation !== inv ||
    !$('#confirm-inviter-fingerprint', form)?.checked
  )
    return;
  assertInvitationCurrent(inv);
  const r = await action('pair', { invitation: inv });
  await refresh();
  if (!modal.open || !form.isConnected || reviewedInvitation !== inv) return;
  openDialog(
    'pair-wait',
    'Check both devices',
    '<div class="note"><p class="uppercase-label">Your fingerprint · ' +
      esc(myname()) +
      '</p><span class="fingerprint">' +
      esc(fingerprint(S.self.id)) +
      '</span></div><div class="note section-gap"><p class="uppercase-label">Inviting device · ' +
      esc(inv.device.name || 'Inviting device') +
      '</p><span class="fingerprint">' +
      esc(fingerprint(inv.device.id)) +
      '</span></div><div id="pair-wait-live" class="micro section-gap" aria-live="polite" data-id="' +
      esc(inv.device.id) +
      '"></div><div id="pair-wait-retry" class="section-gap" hidden>' +
      btn('Use another invitation', 'join', 'secondary', 'link') +
      '</div>',
    {
      kicker: 'Pairing / Step 3',
      lead:
        r.message ||
        'On the inviting device, compare the request with your fingerprint below. Approve only if it matches.',
      foot: btn('Back to the desk', 'done-desk', 'primary', 'check'),
    },
  );
  updatePairWait();
}
async function decodeQR(file) {
  if (!file) return;
  const attempt = ++qrDecodeAttempt;
  if (file.size > MAX_QR_IMAGE_BYTES)
    throw Error('Choose a still QR image no larger than 16 MiB, or paste the invitation.');
  const origin = $('#join-payload'),
    bytes = await file.arrayBuffer(),
    header = inspectQRImageHeader(bytes);
  if (attempt !== qrDecodeAttempt || !origin?.isConnected || activeDialog !== 'join' || !modal.open)
    return;
  const frozen = new Blob([bytes], { type: header.mime });
  await import('./vendor/jsqr.js');
  if (attempt !== qrDecodeAttempt || !origin.isConnected || activeDialog !== 'join' || !modal.open)
    return;
  let bitmap, objectURL;
  try {
    if (typeof createImageBitmap === 'function') bitmap = await createImageBitmap(frozen);
    else {
      objectURL = URL.createObjectURL(frozen);
      bitmap = new Image();
      bitmap.src = objectURL;
      await bitmap.decode();
    }
    const w = bitmap.width,
      h = bitmap.height;
    if (
      !w ||
      !h ||
      w > 4096 ||
      h > 4096 ||
      w * h > MAX_QR_IMAGE_PIXELS ||
      !((w === header.width && h === header.height) || (h === header.width && w === header.height))
    )
      throw Error(
        'The QR image dimensions did not match a supported still image. Use a smaller image or paste the invitation.',
      );
    if (
      attempt !== qrDecodeAttempt ||
      !origin.isConnected ||
      activeDialog !== 'join' ||
      !modal.open
    )
      return;
    const scale = Math.min(1, 1900 / Math.max(bitmap.width, bitmap.height));
    const c = document.createElement('canvas');
    c.width = Math.max(1, Math.round(bitmap.width * scale));
    c.height = Math.max(1, Math.round(bitmap.height * scale));
    const ctx = c.getContext('2d', { willReadFrequently: true });
    ctx.drawImage(bitmap, 0, 0, c.width, c.height);
    const im = ctx.getImageData(0, 0, c.width, c.height);
    const result = window.jsQR(im.data, im.width, im.height, { inversionAttempts: 'attemptBoth' });
    if (!result?.data)
      throw Error(
        'No readable QR code was found. Crop the image more tightly or paste the invitation.',
      );
    rawInvitationText(result.data);
    if (
      attempt === qrDecodeAttempt &&
      modal.open &&
      activeDialog === 'join' &&
      origin.isConnected
    ) {
      const area = $('#join-payload');
      area.value = result.data;
      area.focus();
      toast('Invitation read. Select Review invitation to inspect its identity.');
    }
  } catch (e) {
    if (['InvalidStateError', 'EncodingError', 'NotSupportedError'].includes(e?.name))
      throw Error(
        'The still image could not be decoded. Try a smaller PNG, JPEG or WebP image, or paste the invitation.',
      );
    throw e;
  } finally {
    bitmap?.close?.();
    if (objectURL) URL.revokeObjectURL(objectURL);
  }
}
function reviewPair(id) {
  const r = incomingReq().find((x) => x.id === id);
  if (!r) throw Error('This pairing request is no longer pending.');
  const fp = r.fingerprint || r.peerId || r.deviceId || r.device?.id || r.id;
  openDialog(
    'review-pair',
    'Trust this device?',
    '<div class="note"><div class="row-title">' +
      esc(r.name || 'Unverified device') +
      '</div><span class="fingerprint">' +
      esc(fingerprint(fp)) +
      '</span></div><p class="micro section-gap">Compare this fingerprint with the identity displayed on the other device. A familiar name alone is not proof.</p><label class="toggle section-gap"><input id="confirm-fingerprint" type="checkbox"><span>I recognize this device and checked its identity.</span></label>',
    {
      kicker: 'Pairing / Approval',
      lead: 'Trust permits encrypted connections. File offers require approval unless both devices later enable safe automatic changes on a specific folder link.',
      foot:
        btn('Decline', 'reject-pair', 'secondary', 'x', idAttr(id)) +
        btn('Trust device', 'approve-pair', 'primary', 'shield', idAttr(id) + ' disabled'),
    },
  );
}
function deviceDialog(id) {
  const own = id === S.self.id;
  const p = own ? S.self : peers().find((x) => x.id === id);
  if (!p) throw Error('That device is no longer in your trust list.');
  const addr = p.address || p.addresses?.[0] || '';
  const addresses = own ? array(S.self.addresses) : [];
  const line = (label, v) =>
    '<div class="meta-line"><span>' + esc(label) + '</span><span>' + esc(v) + '</span></div>';
  let details =
    '<div class="meta-grid">' +
    line('Relationship', own ? 'This device' : 'Trusted peer') +
    (addr ? line('Local address', addr) : '') +
    (when(p.lastSeen) ? line('Last contact', when(p.lastSeen)) : '') +
    '</div><p class="uppercase-label">Certificate fingerprint</p><span class="fingerprint">' +
    esc(fingerprint(p.id)) +
    '</span>';
  if (addresses.length > 1)
    details +=
      '<details class="section-gap"><summary>Network addresses</summary><p>' +
      addresses.map(esc).join('<br>') +
      '</p></details>';
  if (!own)
    details +=
      '<details class="section-gap"><summary>Update a known address</summary><p>Use the peer’s current local IP address and port. Its pinned identity must still match.</p><form id="address-form" data-id="' +
      esc(id) +
      '" class="form-stack"><label class="field">Local address<input id="peer-address" required maxlength="320" value="' +
      esc(addr) +
      '" spellcheck="false" autocomplete="off"></label><button type="submit" class="btn secondary">Save address</button></form></details>';
  openDialog('device', p.name || shortId(id), details, {
    kicker: own ? 'This device' : 'Trusted device',
    foot: own
      ? btn('Done', 'close', 'primary', 'check')
      : btn('Remove trust…', 'confirm-revoke', 'danger', 'x', idAttr(id)) +
        btn('Done', 'close', 'secondary'),
  });
}
let manifestLoad = null,
  reviewedOffer = null;
function stopManifestLoad() {
  manifestLoad?.abort();
  manifestLoad = null;
}
async function fetchManifest(summary, which) {
  if (completeManifest(summary)) return summary;
  const controller = new AbortController();
  stopManifestLoad();
  manifestLoad = controller;
  const timeout = setTimeout(() => controller.abort(), 8000);
  try {
    const full = await api.action(
      'transferDetails',
      { id: summary.id, direction: which },
      { signal: controller.signal },
    );
    if (manifestLoad !== controller || !modal.open) return null;
    return validateDetail(summary, full, which);
  } catch (e) {
    if (manifestLoad !== controller || !modal.open) return null;
    throw e;
  } finally {
    clearTimeout(timeout);
    if (manifestLoad === controller) manifestLoad = null;
  }
}
async function reviewOffer(id) {
  reviewedOffer = null;
  let o = array(S.offers).find((x) => x.id === id);
  if (!o || o.status !== 'pending') throw Error('This offer is no longer waiting for approval.');
  if (!completeManifest(o)) {
    openDialog(
      'offer-loading',
      'Loading full incoming manifest',
      '<p role="status" class="boot"><span class="loader"></span> Retrieving all ' +
        fileCount(o) +
        ' local offer paths…</p>',
      {
        kicker: 'Incoming offer',
        lead: 'Only a complete manifest can be accepted.',
        foot: btn('Cancel', 'close', 'secondary'),
      },
    );
    try {
      o = await fetchManifest(o, 'incoming');
      if (!o || activeDialog !== 'offer-loading' || !modal.open) return;
      if (o.status !== 'pending') throw Error('This offer is no longer waiting for approval.');
    } catch (e) {
      if (activeDialog === 'offer-loading' && modal.open)
        openDialog(
          'manifest-error',
          'Couldn’t load complete files',
          '<p class="note error">' + esc(safeMessage(e)) + '</p>',
          {
            kicker: 'Incoming offer',
            lead: 'No acceptance was sent. Try again to review the complete manifest.',
            foot:
              btn('Cancel', 'close', 'secondary') +
              btn('Try again', 'review-offer', 'primary', 'refresh', idAttr(id)),
          },
        );
      return;
    }
  }
  if (!completeManifest(o)) throw Error('Complete incoming manifest required.');
  if (o.orphan || (o.auto && o.autoReviewReason)) {
    openDialog(
      'unavailable-offer',
      'Folder transfer needs attention',
      '<p class="note warning">' +
        esc(
          o.autoReviewReason ||
            'The original folder grant is no longer linked. This staged folder transfer cannot be received as ordinary inbox files.',
        ) +
        '</p>',
      {
        kicker: 'Folder links / Interrupted',
        lead: 'Cancel this receipt, then check the original selected folders with a fresh manual preview. No new directory is authorized.',
        foot:
          btn('Not now', 'close', 'secondary') +
          btn('Cancel transfer…', 'confirm-cancel', 'danger', 'x', idAttr(id)),
      },
    );
    return;
  }
  const dest = o.profile
    ? '<p class="note">These files belong to folder link <strong>' +
      esc(o.profile) +
      '</strong>. Acceptance stores a private verified copy first; preview and apply the folder update separately.</p>'
    : ios()
      ? '<p class="note">Files arrive in the private app inbox. Review and export copies from the inbox using Files after receipt.</p>'
    : mobile()
      ? '<p class="note">Files arrive in the app inbox. Use “Save to folder” after receipt to export copies with the Android picker.</p>'
      : '<label class="field">Receive folder<input id="offer-root" maxlength="4096" value="' +
        esc(S.settings.receiveRoot || '') +
        '" placeholder="Use your default inbox" autocomplete="off" spellcheck="false"><small>Leave blank to use the configured inbox.</small></label>' +
        btn(
          'Choose folder…',
          'choose-folder',
          'text compact',
          'folder',
          'data-field="offer-root" data-purpose="receive"',
        );
  openDialog(
    'offer',
    'Review incoming files',
    '<div class="meta-grid"><div class="meta-line"><span>From</span><span>' +
      esc(device(o.peerId).name) +
      '</span></div><div class="meta-line"><span>Offer</span><span>' +
      esc(plural(fileCount(o), 'file') + ' · ' + bytes(progress(o).size)) +
      '</span></div></div>' +
      '<div id="manifest-container"></div>' +
      dest,
    {
      kicker: 'Incoming offer',
      lead: 'Accept only files you expect. Received files are never opened automatically.',
      foot:
        btn('Decline', 'reject-offer', 'secondary', 'x', idAttr(id)) +
        btn('Accept files', 'accept-offer', 'primary', 'receive', idAttr(id)),
    },
  );
  mountFiles($('#manifest-container', panel), o.files, o.progress);
  reviewedOffer = o;
}
const detailSession = {
  id: '',
  which: '',
  files: null,
  lastBody: '',
  lastFoot: '',
  revision: '',
  request: null,
  failedAt: 0,
};
function resetDetail() {
  detailSession.request?.abort();
  Object.assign(detailSession, {
    id: '',
    which: '',
    files: null,
    lastBody: '',
    lastFoot: '',
    revision: '',
    request: null,
    failedAt: 0,
  });
}
async function transferDialog(id, which) {
  const summary = actRows().find((x) => x.id === id && (!which || direction(x) === which));
  if (!summary) throw Error('That activity entry is no longer available.');
  which = direction(summary);
  let full = summary;
  if (!completeManifest(summary)) {
    openDialog(
      'transfer-loading',
      'Loading transfer details',
      '<p role="status" class="boot"><span class="loader"></span> Retrieving the complete local manifest…</p>',
      {
        kicker: which === 'incoming' ? 'Incoming transfer' : 'Outgoing transfer',
        foot: btn('Cancel', 'close', 'secondary'),
      },
    );
    try {
      full = await fetchManifest(summary, which);
      if (!full || !modal.open || activeDialog !== 'transfer-loading') return;
    } catch (e) {
      if (modal.open && activeDialog === 'transfer-loading') {
        openDialog(
          'manifest-error',
          'Couldn’t load complete files',
          '<p class="note error">' + esc(safeMessage(e)) + '</p>',
          {
            kicker: 'Activity / Details',
            foot:
              btn('Cancel', 'close', 'secondary') +
              btn(
                'Try again',
                'detail-transfer',
                'primary',
                'refresh',
                idAttr(id) + ' data-direction="' + which + '"',
              ),
          },
        );
      }
      return;
    }
  }
  if (!completeManifest(full)) throw Error('Complete manifest required.');
  resetDetail();
  const view = detailParts(full);
  openDialog(
    'transfer',
    'Transfer details',
    '<div id="live-transfer">' +
      view.body +
      '</div><p id="detail-progress-note" class="micro" role="status" hidden></p><div id="manifest-container"></div>',
    {
      kicker: which === 'incoming' ? 'Incoming transfer' : 'Outgoing transfer',
      foot: view.foot,
    },
  );
  Object.assign(detailSession, {
    id,
    which,
    lastBody: view.body,
    lastFoot: view.foot,
    revision: detailRevision(summary),
    files: mountFiles($('#manifest-container', panel), full.files, full.progress),
  });
}
function detailParts(t) {
  return transferParts(t, {
    name: device(t.peerId).name,
    canExport: typeof native()?.exportInbox === 'function',
    canExportIOS: iosFiles(),
    rate: observedRates.text(t),
  });
}
function detailNote(text) {
  const el = $('#detail-progress-note', panel);
  if (el) {
    el.textContent = text;
    el.hidden = !text;
  }
}
async function refreshFullProgress(t, revision) {
  if (detailSession.request || Date.now() - detailSession.failedAt < 4000) return;
  const controller = new AbortController();
  detailSession.request = controller;
  const timeout = setTimeout(() => controller.abort(), 8000);
  try {
    const response = await api.action(
      'transferDetails',
      { id: t.id, direction: detailSession.which },
      { signal: controller.signal },
    );
    if (detailSession.request !== controller || activeDialog !== 'transfer' || !modal.open) return;
    const full = validateDetail(t, response, detailSession.which);
    // The manifest view is mounted once. Update just the facts in existing
    // rows so an expanded path, file filter and keyboard focus survive polls.
    detailSession.files?.updateProgress(full.progress);
    detailSession.revision = revision;
    detailSession.failedAt = 0;
    detailNote('');
  } catch (e) {
    if (detailSession.request === controller && modal.open && activeDialog === 'transfer') {
      detailSession.failedAt = Date.now();
      detailNote(
        'File-level progress is temporarily stale. The service will retry; re-open details if necessary.',
      );
    }
  } finally {
    clearTimeout(timeout);
    if (detailSession.request === controller) detailSession.request = null;
  }
}
function updateTransferDetails() {
  const t = actRows().find(
    (x) => x.id === detailSession.id && direction(x) === detailSession.which,
  );
  const el = $('#live-transfer'),
    footer = $('.dialog-foot', panel);
  if (!el || !footer) return;
  if (!t) {
    detailNote('This local activity entry is no longer retained.');
    footer.replaceChildren();
    return;
  }
  const view = detailParts(t);
  if (view.body !== detailSession.lastBody) {
    el.innerHTML = view.body;
    detailSession.lastBody = view.body;
  }
  if (view.foot !== detailSession.lastFoot) {
    const old = footer.contains(document.activeElement)
      ? document.activeElement.dataset.action
      : null;
    footer.innerHTML = view.foot;
    detailSession.lastFoot = view.foot;
    if (old)
      (
        [...footer.querySelectorAll('button')].find((x) => x.dataset.action === old) ||
        footer.querySelector('button')
      )?.focus({ preventScroll: true });
  }
  if (completeManifest(t)) detailSession.files?.updateProgress(t.progress);
  else {
    const revision = detailRevision(t);
    if (revision !== detailSession.revision) void refreshFullProgress(t, revision);
  }
}
function settingsDialog() {
  const s = S.settings;
  openDialog(
    'settings',
    'Preferences',
    '<form id="settings-form" class="form-stack"><label class="field">Device name<input id="pref-name" required maxlength="64" value="' +
      esc(s.deviceName || myname()) +
      '" autocomplete="off"><small>' + (ios() ? 'Shown in invitations and trusted peer lists.' : 'Visible to peers when discovery is enabled.') + '</small></label>' +
      (ios() ? '<p class="note">Pair using a QR image or a pasted invitation. Automatic nearby broadcast discovery is not enabled on iOS.</p>' :
        '<label class="toggle"><input id="pref-discovery" type="checkbox" ' + (s.discovery !== false ? 'checked' : '') +
        '><span>Nearby discovery<small>Advertise this device on your local network. Discovered peers are not automatically trusted.</small></span></label>') +
      '<label class="field">Appearance<select id="pref-theme">' +
      [
        ['system', 'Follow system'],
        ['light', 'Light'],
        ['dark', 'Dark'],
      ]
        .map(
          ([k, v]) =>
            '<option value="' +
            k +
            '" ' +
            ((s.theme || 'system') === k ? 'selected' : '') +
            '>' +
            v +
            '</option>',
        )
        .join('') +
      '</select></label>' +
      (!mobile()
        ? '<label class="field">Default receive folder<input id="pref-root" maxlength="4096" value="' +
          esc(s.receiveRoot || '') +
          '" placeholder="App inbox" autocomplete="off" spellcheck="false"><small>Applies to offers you accept. Never choose a system directory.</small></label>' +
          btn(
            'Choose receive folder…',
            'choose-folder',
            'secondary compact',
            'folder',
            'data-field="pref-root" data-purpose="receive"',
          )
        : '') +
      speedField(s) +
      '<button type="submit" class="btn primary">' +
      icon('check') +
      'Save preferences</button></form><hr>' +
      androidBackground() +
      androidNativeMode() +
      (ios() ? '<details class="section-gap"><summary>Transfers on iOS</summary><p>Allow local-network access when iOS asks. Keep OfflineBridge in the foreground during transfers; there is no guaranteed background service. Pair with a QR image or invitation.</p></details>' : '') +
      stageManagement() +
      localRecoverySection(true) +
      '<details><summary>Privacy and identity</summary><p>File transfers and folder comparisons travel over authenticated, encrypted device-to-device connections. The interface runs on this device. No account or cloud relay is required.</p><p class="uppercase-label">This device’s fingerprint</p><span class="fingerprint">' +
      esc(fingerprint(S.self.id)) +
      '</span></details>' +
      '<details class="section-gap"><summary>Devices can’t connect?</summary><p>Use the same Wi-Fi or personal hotspot. Guest Wi-Fi may isolate devices even when both appear online. Try a personal hotspot or a trusted private network instead.</p><p>If discovery is unavailable, use a fresh invitation with the current local address. In Windows, allow OfflineBridge only on the trusted private network. Don’t disable the firewall or open a public router port.</p></details>' +
      shortcutHelp() +
      quitSection(),
    {
      kicker: 'This device',
      lead: 'Control what this device shares and where accepted files go.',
      focus: '#pref-name',
    },
  );
}
function profileScopeDialog(id) {
  const p = array(S.profiles).find((x) => x.id === id);
  if (!p) throw Error('This folder link is no longer available.');
  openDialog('profile-scope', 'Sharing scope', scopeMarkup(p, device(p.peerId).name, ios() ? 'ios' : mobile()), {
    kicker: 'Folder links / ' + p.name,
    lead:p.enabled===false?'This link is disabled and grants no network access. The retained folder and rules are shown for reference. Use Local-only recovery to recover retained local copies, or remove this link to reauthorize later.':'Only the listed local folder and the saved immutable exclusions are authorized for this link.',
    foot:
      btn('Remove link…', 'remove-profile', 'danger', 'trash', idAttr(id)) +
      btn('Done', 'close', 'primary'),
  });
}
function resetProfileConsent() {
  const form = $('#profile-form');
  if (!form) return;
  const checkbox = $('#profile-grant', form),
    submit = $('button[type=submit]', form);
  if (checkbox) checkbox.checked = false;
  if (submit) submit.disabled = true;
  const peer = $('#profile-peer', form)?.value;
  const label = $('#profile-consent-peer', form);
  if (label) label.textContent = peer ? device(peer).name : 'the selected trusted peer';
}
function profileDialog() {
  if (S.capabilities.folderSync === false)
    throw Error('Folder links are not available in this build.');
  if (!peers().length) {
    openDialog(
      'profile',
      'Pair a device first',
      '<p class="note">A folder link authorizes access to one selected folder. Pair and verify a device before creating one.</p>',
      { kicker: 'Folder links', foot: btn('Pair a device', 'show-invite', 'primary', 'link') },
    );
    return;
  }
  const rootField = ios()
    ? '<p class="note">Folder links use the private sync workspace. Import selected files and export copies separately using the private sync workspace controls.</p>'
    : mobile()
    ? '<p class="note">Use the app’s sync workspace. Folder links read and write this private mirror. Use Phone folder access to import from or save to the original folder.</p>'
    : '<label class="field">Local folder<input id="profile-root" maxlength="4096" required placeholder="Select or enter the folder you authorize" spellcheck="false" autocomplete="off"></label>' +
      btn(
        'Choose local folder…',
        'choose-folder',
        'secondary compact',
        'folder',
        'data-field="profile-root" data-purpose="sync"',
      );
  openDialog(
    'profile',
    'New folder link',
    '<form id="profile-form" class="form-stack"><label class="field">Link name<input id="profile-name" required maxlength="96" placeholder="e.g. Field notes" autocomplete="off"><small>Use the same link name on both devices.</small></label><label class="field">Trusted peer<select id="profile-peer" required><option value="">Choose device</option>' +
      peers()
        .map(
          (p) =>
            '<option value="' +
            esc(p.id) +
            '" ' +
            (peers().length === 1 ? 'selected' : '') +
            '>' +
            esc(p.name || shortId(p.id)) +
            '</option>',
        )
        .join('') +
      '</select></label>' +
      rootField +
      (S.capabilities.folderExclusions ? exclusionFields(ios() ? 'ios' : mobile()) : '') +
      '<p class="note warning">Choose a dedicated sharing folder, not your whole home, a system folder, a drive root or a folder containing credentials.</p>' +
      '<label class="toggle"><input id="profile-grant" required type="checkbox"><span>Allow <strong id="profile-consent-peer">' +
      esc(peers().length === 1 ? peers()[0].name : 'the selected trusted peer') +
      '</strong> to compare and exchange included regular files in this selected folder. I reviewed what I am authorizing.</span></label><button type="submit" class="btn primary" disabled>' +
      icon('link') +
      'Create folder link</button></form>',
    {
      kicker: 'Folder links / New',
      lead: 'Create a matching link on your peer with the same name and, when available, the same exclusions. Preview before applying changes.',
      focus: '#profile-name',
    },
  );
}
let planPage = 0;
const planItems = (r) => array(r.actions || r.plan?.actions || r.changes);
function comparisonErrorDialog(id, message) {
  const kind = comparisonErrorKind(message);
  const scope = kind === 'limit' || kind === 'exclusions';
  openDialog(
    'preview-error',
    kind === 'limit' ? 'Folder comparison limit reached' : 'Couldn’t compare folders',
    '<p class="note error" role="alert">' + esc(message) + '</p>',
    {
      kicker: 'Folder links / Preview',
      lead: comparisonErrorLead(kind),
      foot:
        scope && S?.capabilities?.folderExclusions
          ? btn('Close', 'close', 'text') +
            btn('Try again', 'preview-sync', 'secondary', 'refresh', idAttr(id)) +
            btn(
              kind === 'limit' ? 'Review sharing scope' : 'Review my exclusions',
              'profile-scope',
              'primary',
              'shield',
              idAttr(id),
            )
          : btn('Close', 'close', 'secondary') +
            btn('Try again', 'preview-sync', 'primary', 'refresh', idAttr(id)),
    },
  );
}
async function getPreview(id) {
  preview = null;
  openDialog(
    'preview-loading',
    'Comparing folders',
    '<p class="boot"><span class="loader"></span> Comparing the selected folders…</p>',
    {
      kicker: 'Folder links / Preview',
      lead: 'This step reads the authorized folders. No changes are applied.',
    },
  );
  const request = $('.dialog-body', panel);
  try {
    const r = await action('previewSync', { id });
    if (!modal.open || activeDialog !== 'preview-loading' || !request?.isConnected) return;
    previewFailures.delete(id);
    render();
    preview = { id, ...r };
    planPage = 0;
    showPreview();
  } catch (e) {
    const message = safeMessage(e),
      kind = comparisonErrorKind(message);
    if (kind === 'limit') {
      previewFailures.set(id, message);
      if (current === 'sync') render();
    }
    if (modal.open && activeDialog === 'preview-loading' && request?.isConnected)
      comparisonErrorDialog(id, message);
  }
}
function showPreview() {
  const r = preview;
  if (!r) return;
  const acts = planItems(r);
  const id = r.id;
  const planId = r.planId || r.plan?.id || '';
  const pageSize = 32;
  const pages = Math.max(1, Math.ceil(acts.length / pageSize));
  const warnings = array(r.warnings || r.plan?.warnings);
  const typeOf = (a) => String(a.kind || a.type || a.action || a.op || 'change');
  const isChange = (a) => ['send', 'receive', 'conflict'].includes(typeOf(a).toLowerCase());
  const effective = acts.filter(isChange);
  const reviewOnly = acts.filter((a) => /delete|trash|remove/.test(typeOf(a)));
  const hasRisk = effective.some((a) => typeOf(a) === 'conflict');
  const list = acts
    .slice(planPage * pageSize, (planPage + 1) * pageSize)
    .map(
      (a, j) =>
        '<div class="plan-line">' +
        badge(
          typeOf(a).replaceAll('_', ' '),
          /conflict|delete|trash/i.test(typeOf(a)) ? 'wait' : 'neutral',
        ) +
        '<div class="row-copy"><span '+exactPathAttrs(a.path||a.sourcePath||a.destination||'Selected item','row-title')+'>' +
        esc(a.path || a.sourcePath || a.destination || 'Selected item') +
        '</span><span class="row-desc">' +
        esc(a.reason || a.description || '') +
        '</span>' +
        archiveOption(a, planPage * pageSize + j) +
        '</div></div>',
    )
    .join('');
  let body =
    '<div class="note"><strong>' +
    esc(plural(effective.length, 'transfer action')) +
    '</strong>. ' +
    (reviewOnly.length
      ? esc(plural(reviewOnly.length, 'deletion or delete/edit item')) +
        ' left unchanged by Apply preview. An eligible local survivor can be archived separately. '
      : '') +
    'This is a preview, not a completed sync.</div>' +
    (warnings.length
      ? '<ul class="note warning">' +
        warnings
          .map(
            (w) =>
              '<li>' + esc(typeof w === 'string' ? w : w.message || JSON.stringify(w)) + '</li>',
          )
          .join('') +
        '</ul>'
      : '') +
    (acts.length
      ? '<div class="plan-list" data-scroll-region="Reviewed folder changes">' + list + '</div>'
      : empt('check', 'No changes to apply', 'The service returned an empty change list.')) +
    (pages > 1
      ? '<div class="spread">' +
        btn('Previous', 'plan-prev', 'text compact', '', planPage ? '' : 'disabled') +
        '<span class="micro">' +
        (planPage + 1) +
        ' of ' +
        pages +
        '</span>' +
        btn('Next', 'plan-next', 'text compact', '', planPage + 1 < pages ? '' : 'disabled') +
        '</div>'
      : '');
  if (hasRisk)
    body +=
      '<label class="toggle section-gap"><input id="confirm-plan" type="checkbox"><span>I reviewed the conflict-copy actions in this preview.</span></label>';
  openDialog('preview', 'Review folder changes', body, {
    kicker: 'Folder links / Preview',
    lead: 'Only the displayed plan is eligible to apply. If either side changes, request another preview.',
    foot:
      btn('Cancel', 'close', 'secondary') +
      btn(
        'Apply preview',
        'apply-sync',
        'primary',
        'check',
        idAttr(id) +
          ' data-plan="' +
          esc(planId) +
          '" ' +
          (!effective.length || !planId || hasRisk ? 'disabled' : ''),
      ),
  });
}
function reviewArchive(index) {
  const row = planItems(preview || {})[index];
  if (!preview?.planId || !eligibleArchive(row))
    throw Error('Get a fresh preview of an unchanged local survivor first.');
  archiveRequest = {
    profileId: preview.profileId || preview.id,
    planId: preview.planId,
    path: row.path,
  };
  openDialog('archive-confirm', 'Archive this local copy?', archiveConfirmation(row), {
    kicker: 'Folder links / One-file archive',
    lead: 'Keeping the local file is the default. Archiving is a separate decision, never part of automatic sync.',
    foot:
      btn('Keep local copy', 'keep-local-copy', 'secondary') +
      btn('Archive local copy', 'commit-archive', 'danger', 'folder', 'disabled'),
  });
}
async function doArchive() {
  if (!archiveRequest || !$('#confirm-archive')?.checked)
    throw Error('Read and confirm the one-file archive first.');
  const request = archiveRequest;
  let r;
  try {
    r = await action('archiveLocal', { ...request, confirmArchive: true });
  } catch (e) {
    preview = null;
    archiveRequest = null;
    const partial = e.partial?.kind === 'archive' ? e.partial : null;
    openDialog(
      'archive-result',
      partial ? 'Inspect the archive recovery record' : 'Archive not confirmed',
      '<p class="note warning">' +
        esc(safeMessage(e)) +
        '</p>' +
        (partial ? receiptBody(partial) : ''),
      {
        kicker: 'Folder links / Archive',
        lead: partial
          ? 'A recovery record exists. Check Versions and the original path before acting. Do not retry the old plan.'
          : 'The local service did not confirm an archive. Check the files and compare again before choosing another action.',
        foot: partial
          ? receiptButtons(request.profileId, request.path)
          : btn('Compare again', 'preview-sync', 'primary', 'refresh', idAttr(request.profileId)),
      },
    );
    return;
  }
  preview = null;
  archiveRequest = null;
  await refresh(true);
  if (!r?.archived || !r.versionId)
    throw Error(
      'The service did not confirm an archive version. Inspect Versions before continuing.',
    );
  openDialog('archive-result', 'Local copy archived', receiptBody(r), {
    kicker: 'Folder links / Recovery receipt',
    lead: 'The previous bytes can be restored from Versions. Other paths and the peer were not changed. Compare again to review anything else.',
    foot: receiptButtons(request.profileId, request.path),
  });
}
async function chooseFolder(button) {
  const f = document.getElementById(button.dataset.field);
  if (!f) throw Error('Folder input is unavailable.');
  if (mobile()) throw Error(ios() ? 'Use the private sync workspace controls on iOS.' : 'Use the Android folder picker from Folder links.');
  try {
    const r = await action('chooseFolder', { purpose: button.dataset.purpose || 'receive' });
    const chosen = r.path || r.root || r.folder;
    if (chosen) {
      f.value = chosen;
      if (f.id === 'profile-root') resetProfileConsent();
      f.focus();
    } else if (!r.canceled && !r.cancelled)
      throw Error(
        'No folder was selected. Enter a path manually if your system picker is unavailable.',
      );
  } catch (e) {
    f.focus();
    throw e;
  }
}
async function nativeMethod(m) {
  const r = await callNative(native(), m);
  const receipt = copyReceipt(r);
  if (r.ok === false && !receipt && !['canceled', 'cancelled'].includes(r.status))
    throw Error(r.message || 'Android did not complete the action.');
  if (m === 'openNativeMode') {
    good(
      r.message ||
        (['canceled', 'cancelled'].includes(r.status)
          ? 'Switch canceled.'
          : 'Opening native transfer mode.'),
    );
    return;
  }
  await nativeMetadata();
  await refresh(true);
  if (receipt) {
    openDialog(
      'native-receipt',
      receipt.partial ? 'Some files need attention' : 'Copy complete',
      '<dl class="file-meta native-receipt">' +
        receipt.rows
          .map(([label, value]) => '<dt>' + esc(label) + '</dt><dd>' + esc(value) + '</dd>')
          .join('') +
        '</dl>',
      {
        kicker: 'Android / Copy receipt',
        lead: receipt.summary || 'Android reported these results for this copy operation.',
        foot: btn('Done', 'close', 'primary', 'check'),
      },
    );
    return;
  }
  const msg =
    m === 'syncFolderStatus'
      ? folderLabel(r)
      : m === 'backgroundStatus'
        ? backgroundLabel(r)
        : r.message ||
          (['canceled', 'cancelled'].includes(r.status)
            ? 'Canceled.'
            : 'Android action completed.');
  const el = $('#background-status');
  if (el && typeof androidStatus.background?.enabled === 'boolean')
    el.textContent = backgroundLabel(androidStatus.background);
  good(msg);
}

async function nativeMetadata() {
  const changed = await androidStatus.update(native());
  if (changed && S) {
    if (current === 'sync' || current === 'desk') render();
    const el = $('#background-status');
    if (el) el.textContent = backgroundLabel(androidStatus.background);
  }
}

function acceptSelection(entries) {
  const seen = new Set(queue.map((x) => x.path.normalize('NFC').toLowerCase()));
  let dupe = 0,
    invalid = 0;
  const add = [];
  let size = queue.reduce((n, x) => n + x.file.size, 0);
  for (const e of entries) {
    const path = e.path || e.file?.webkitRelativePath || e.file?.name;
    if (!(e.file instanceof File) || !safeRelPath(path)) {
      invalid++;
      continue;
    }
    const key = path.normalize('NFC').toLowerCase();
    if (seen.has(key)) {
      dupe++;
      continue;
    }
    if (e.file.size > MAX_FILE) {
      toast('Nothing added: ' + path + ' exceeds the 64 GiB file limit.');
      return;
    }
    size += e.file.size;
    if (size > MAX_OFFER || queue.length + add.length + 1 > MAX_FILES) {
      toast(
        'Nothing added. One offer supports up to 512 files and 128 GiB; select a smaller group.',
      );
      return;
    }
    seen.add(key);
    add.push({ file: e.file, path, stagedId: null });
  }
  queue.push(...add);
  render();
  const notes = [];
  if (add.length) notes.push(plural(add.length, 'file') + ' selected');
  if (dupe) notes.push(plural(dupe, 'duplicate name') + ' skipped');
  if (invalid) notes.push(plural(invalid, 'unsupported path') + ' skipped');
  if (notes.length) toast(notes.join(' · ') + '.');
}
async function readDrop(dt) {
  const entries = [],
    items = [...(dt.items || [])].filter((i) => i.kind === 'file');
  const boundary = () => {
    if (entries.length > MAX_FILES)
      throw Error('Nothing added. Select at most 512 files in one offer.');
  };
  async function walk(entry, base = '', depth = 0) {
    if (depth > 32) throw Error('That folder tree is too deep. Select a smaller subfolder.');
    boundary();
    const path = base ? base + '/' + entry.name : entry.name;
    if (entry.isFile) {
      const file = await new Promise((res, rej) => entry.file(res, rej));
      entries.push({ path, file });
      boundary();
      return;
    }
    if (entry.isDirectory) {
      const reader = entry.createReader();
      for (;;) {
        const group = await new Promise((res, rej) => reader.readEntries(res, rej));
        if (!group.length) break;
        for (const c of group) await walk(c, path, depth + 1);
      }
    }
  }
  if (items.length && items.every((i) => typeof i.webkitGetAsEntry === 'function')) {
    const roots = items.map((i) => i.webkitGetAsEntry()).filter(Boolean);
    for (const e of roots) await walk(e);
  } else
    for (const f of dt.files || []) entries.push({ file: f, path: f.webkitRelativePath || f.name });
  if (!entries.length)
    throw Error(
      'No regular files were found in that selection. Empty folders are not transferred.',
    );
  acceptSelection(entries);
}
async function sendQueue() {
  if (staging) return;
  if (!queue.length || !peers().some((p) => p.id === selected))
    throw Error('Choose files and a trusted recipient before sending.');
  const target = selected;
  staging = true;
  stageController = new AbortController();
  const cancelled = stageController;
  let prior = 0;
  const size = queue.reduce((n, x) => n + x.file.size, 0);
  const group = crypto.randomUUID?.() || String(Date.now()) + '-' + String(Math.random()).slice(2);
  function updateStage(text) {
    stagePosition = text;
    const el = $('#stage-progress');
    if (el) el.textContent = text;
  }
  stagePosition = 'Preparing the selected files locally…';
  render();
  try {
    for (let i = 0; i < queue.length; i++) {
      if (cancelled.signal.aborted) throw new DOMException('Canceled', 'AbortError');
      const item = queue[i];
      if (item.stagedId) {
        prior += item.file.size;
        continue;
      }
      updateStage('Preparing ' + (i + 1) + ' of ' + queue.length + ': ' + item.path);
      const staged = await api.stage(
        item,
        group,
        (done) => {
          updateStage('Preparing on this device · ' + bytes(prior + done) + ' / ' + bytes(size));
        },
        cancelled.signal,
      );
      item.stagedId = staged.id;
      prior += item.file.size;
    }
    if (cancelled.signal.aborted) throw new DOMException('Canceled', 'AbortError');
    submittingOffer = true;
    updateStage('Sending the encrypted offer…');
    const stop = $('[data-action="stop-stage"]');
    if (stop) stop.disabled = true;
    const r = await action('send', { peerId: target, files: queue.map((x) => x.stagedId) });
    queue = [];
    good(r.message || 'Offer sent. Track receiver approval and progress in Activity.');
  } catch (e) {
    if (e.name === 'AbortError') good('Preparation stopped. No new offer was sent.');
    else {
      if (submittingOffer && !e.status)
        throw Error('The offer response was interrupted. Check Activity before sending again.');
      if (submittingOffer && e.status === 410 && e.missingStageIds?.length) {
        // The service definitively refused this send before admitting a job.
        // Keep valid staged bytes; only the explicitly missing handles are
        // reset. Never automatically queue or replay a mutation.
        const missing = new Set(e.missingStageIds);
        for (const x of queue) if (missing.has(x.stagedId)) x.stagedId = null;
        throw Error('Some private temporary copies were removed. Your selection is retained. This request did not queue an offer. Choose Send offer again to prepare only the missing copies.');
      }
      throw e;
    }
  } finally {
    staging = false;
    submittingOffer = false;
    stageController = null;
    stagePosition = '';
    await refresh(true);
    render();
  }
}
function confirmDialog(actionName, id, titleText, lead, button) {
  openDialog('confirm', titleText, '', {
    kicker: 'Confirmation',
    lead,
    foot:
      btn('Keep as is', 'close', 'secondary') + btn(button, actionName, 'danger', '', idAttr(id)),
  });
}
async function runAction(b) {
  const a = b.dataset.action,
    id = b.dataset.id || '';
  if (a === 'close') {
    closeDialog();
    return;
  }
  if (a === 'confirm-quit') {
    const active = actRows().filter((t) => !isClosed(t.status)).length;
    openDialog(
      'quit',
      'Quit OfflineBridge?',
      '<p class="note warning">' +
        esc(
          active
            ? plural(active, 'active or pending transfer') +
                ' will stop. Use Retry after reopening to resume supported transfers.'
            : 'The local listener and background transfers will stop. No original files are removed.',
        ) +
        '</p>',
      {
        kicker: 'This device',
        lead: 'Closing the browser window alone leaves the local service running. Quit ends the application on this computer.',
        foot:
          btn('Keep running', 'close', 'secondary') +
          btn('Quit OfflineBridge', 'quit', 'danger', 'x'),
      },
    );
    return;
  }
  if (a === 'quit') {
    await action('quit');
    quitting = true;
    connected = false;
    closeDialog();
    lastError = '';
    serviceBox.replaceChildren();
    clearTimeout(timer);
    render();
    return;
  }
  if (a === 'refresh') {
    await refresh(true);
    if (connected) good('Workspace refreshed.');
    return;
  }
  if (a === 'done-desk' || a === 'view-desk' || a === 'view-activity') {
    closeDialog();
    location.hash = a === 'view-activity' ? 'activity' : 'desk';
    if (current === (a === 'view-activity' ? 'activity' : 'desk')) navigate(current);
    return;
  }
  if (a === 'show-invite') {
    await makeInvitation();
    return;
  }
  if (a === 'pair-options') {
    openDialog(
      'pair-options',
      'Pair another device',
      '<div class="form-stack">' +
        btn('Create a one-time invitation', 'show-invite', 'primary', 'plus') +
        btn('Use another device’s invitation', 'join', 'secondary', 'qr') +
        '</div>',
      { kicker: 'Pairing', lead: 'Keep both devices on the same Wi-Fi or hotspot.' },
    );
    return;
  }
  if (a === 'dismiss-pair') {
    await action('rejectPair', { id });
    await refresh(true);
    good('Pairing request dismissed.');
    return;
  }
  if (a === 'capture-qr') {
    $('#qr-camera-input').click();
    return;
  }
  if (a === 'camera') {
    await startCamera();
    return;
  }
  if (a === 'review-incoming') {
    await incomingReview(id);
    return;
  }
  if (a === 'commit-incoming') {
    await commitIncoming(b);
    return;
  }
  if (a === 'local-recovery') {
    startRecoveryDialog();
    return;
  }
  if (a === 'versions') {
    versionDialog(id, b.dataset.localRecovery === 'true');
    return;
  }
  if (a === 'confirm-version-forget' || a === 'confirm-version-repair') {
    const forget = a === 'confirm-version-forget',
      path = b.dataset.path,
      version = b.dataset.version,
      local = b.dataset.localRecovery === 'true';
    recoveryScope(id, local, localRecoveryGrant);
    openDialog(
      'version-confirm',
      forget ? 'Forget this retained version?' : 'Repair this interrupted update?',
      (local ? recoveryFolderNote(localRecoveryGrant) : '') +
        '<p class="note ' +
        (forget ? 'warning' : '') +
        '"><strong '+exactPathAttrs(path)+'>' +
        esc(path) +
        '</strong></p>' +
        (local && !forget ? linkedRestoreFields(localRecoveryGrant) : ''),
      {
        kicker: local ? 'Local-only recovery' : 'Folder links / Recovery',
        localScope: local,
        lead: forget
          ? 'This permanently removes this one settled version’s recovery data. The current file and other retained versions are not changed. Recover a separate copy first if you might need these bytes.'
          : 'The service verifies the retained record and the current original. It can restore a missing original or recognize a completed write, but does not overwrite a newly appeared file.',
        foot:
          (local ? chooseRecoveryAgain() : '') +
          btn('Keep version', 'close', 'secondary') +
          btn(
            forget ? 'Forget version' : 'Repair interrupted update',
            forget ? 'version-forget' : 'version-repair',
            forget ? 'danger' : 'primary',
            forget ? 'trash' : 'refresh',
            recoveryAttrs(id, local) +
              ' data-version="' +
              esc(version) +
              '" data-path="' +
              esc(path) +
              '"' +
              (local && !forget && localRecoveryGrant?.autoMayShare ? ' disabled' : ''),
          ),
      },
    );
    return;
  }
  if (a === 'version-forget' || a === 'version-repair') {
    const forget = a === 'version-forget',
      local = b.dataset.localRecovery === 'true';
    try {
      await action(forget ? 'forgetVersion' : 'recoverVersion', {
        ...recoveryScope(id, local, localRecoveryGrant),
        path: b.dataset.path,
        versionId: b.dataset.version,
        ...(local && !forget
          ? linkedRestoreConsent(localRecoveryGrant, $('#confirm-linked-restore')?.checked)
          : {}),
      });
    } catch (e) {
      throw local ? recoveryError(e) : e;
    }
    await listVersions(id, b.dataset.path, local);
    good(
      forget
        ? 'Version forgotten. Current file unchanged.'
        : 'Recovery record checked and repaired.',
    );
    return;
  }
  if (a === 'version-restore') {
    confirmRestore(
      id,
      b.dataset.path,
      b.dataset.version,
      b.dataset.operation,
      b.dataset.localRecovery === 'true',
    );
    return;
  }
  if (a === 'confirm-clear-stage') {
    confirmDialog(
      'clear-stage',
      '',
      'Clear finished temporary copies?',
      'Remove only private staging copies belonging to completed, declined or canceled sends. Drafts, resumable sends, received files and your originals are kept.',
      'Clear finished copies',
    );
    return;
  }
  if (a === 'clear-stage') {
    const r = await action('clearFinishedStaging');
    await refresh(true);
    settingsDialog();
    good(
      'Removed ' +
        plural(r.count || 0, 'finished temporary copy', 'finished temporary copies') +
        ' (' +
        bytes(r.bytes || 0) +
        ').',
    );
    return;
  }
  if (a === 'confirm-clear-history') {
    confirmDialog(
      'clear-history',
      '',
      'Clear finished send history?',
      'Completed, declined and canceled outgoing records with no remaining temporary copies are removed from this device. Incoming records, active or resumable sends and files on disk stay unchanged.',
      'Clear send history',
    );
    return;
  }
  if (a === 'clear-history') {
    const r = await action('clearHistory');
    closeDialog();
    await refresh(true);
    good('Removed ' + plural(r.count || 0, 'finished send record') + '.');
    return;
  }
  if (a === 'confirm-discard-receipt') {
    confirmDialog(
      'discard-receipt',
      id,
      'Discard this private folder receipt?',
      'The local service will delete the private staged data for this receipt. You will no longer be able to apply this downloaded update. Original files, applied folder contents and retained replacement versions are not changed.',
      'Discard receipt',
    );
    return;
  }
  if (a === 'discard-receipt') {
    await action('discardSyncReceipt', { id });
    closeDialog();
    await refresh(true);
    good('Private folder receipt discarded.');
    return;
  }
  if (a === 'manage-stage') {
    manageStage();
    return;
  }
  if (a === 'discard-stage') {
    await action('discardStage', { id });
    await refresh(true);
    settingsDialog();
    good('Temporary copy removed.');
    return;
  }
  if (a === 'join' || a === 'join-near') {
    joinDialog(a === 'join-near' ? array(S.nearby).find((x) => x.id === id) : null);
    return;
  }
  if (a === 'read-qr') {
    $('#qr-input').click();
    return;
  }
  if (a === 'copy-invite') {
    const text = $('#invite-payload')?.value || qrPayload(invite);
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      good('One-use invitation copied.');
    } catch {
      const f = $('#invite-payload');
      f?.focus();
      f?.select();
      good('Invitation selected. Use your device’s Copy command.');
    }
    return;
  }
  if (a === 'review-pair') {
    reviewPair(id);
    return;
  }
  if (a === 'approve-pair' || a === 'reject-pair') {
    if (a === 'approve-pair' && !$('#confirm-fingerprint')?.checked)
      throw Error('Check the other device’s identity before trusting it.');
    await action(a === 'approve-pair' ? 'approvePair' : 'rejectPair', { id });
    closeDialog();
    await refresh(true);
    good(a === 'approve-pair' ? 'Device trusted.' : 'Pairing request declined.');
    return;
  }
  if (a === 'self' || a === 'show-device') {
    deviceDialog(a === 'self' ? S.self.id : id);
    return;
  }
  if (a === 'confirm-revoke') {
    confirmDialog(
      'revoke',
      id,
      'Remove device trust?',
      'This device will no longer be authorized to connect. To reconnect, verify a new invitation.',
      'Remove trust',
    );
    return;
  }
  if (a === 'revoke') {
    await action('revoke', { peerId: id });
    closeDialog();
    await refresh(true);
    good('Device trust removed.');
    return;
  }
  if (a === 'pick-files' || a === 'pick-folder') {
    if (!staging) $(a === 'pick-files' ? '#file-input' : '#folder-input').click();
    return;
  }
  if (a === 'review-queue') {
    reviewQueue();
    return;
  }
  if (a === 'remove-file') {
    if (!staging) {
      queue.splice(Number(b.dataset.index), 1);
      render();
    }
    return;
  }
  if (a === 'clear-files') {
    if (!staging) {
      queue = [];
      render();
      good('Selection cleared.');
    }
    return;
  }
  if (a === 'send') {
    await sendQueue();
    return;
  }
  if (a === 'stop-stage') {
    if (!submittingOffer) stageController?.abort();
    return;
  }
  if (a === 'review-offer') {
    await reviewOffer(id);
    return;
  }
  if (a === 'accept-offer' || a === 'reject-offer') {
    if (
      a === 'accept-offer' &&
      (!reviewedOffer ||
        reviewedOffer.id !== id ||
        activeDialog !== 'offer' ||
        !completeManifest(reviewedOffer))
    )
      throw Error('Review the complete manifest before accepting files.');
    const destination = $('#offer-root')?.value || '';
    await action(a === 'accept-offer' ? 'accept' : 'reject', {
      id,
      ...(destination ? { destination } : {}),
    });
    closeDialog();
    await refresh(true);
    good(
      a === 'accept-offer'
        ? 'Offer accepted. Files appear after integrity checks.'
        : 'Offer declined.',
    );
    return;
  }
  if (a === 'filter') {
    filter = id;
    ledgerPage = 0;
    render();
    return;
  }
  if (a === 'ledger-prev' || a === 'ledger-next') {
    ledgerPage += a === 'ledger-prev' ? -1 : 1;
    render();
    return;
  }
  if (a === 'copy-inbox') {
    await copyInbox();
    return;
  }
  if (a === 'open-inbox') {
    await action('openInbox');
    good('Inbox opened on this computer.');
    return;
  }
  if (a === 'detail-transfer') {
    await transferDialog(id, b.dataset.direction);
    return;
  }
  if (a === 'confirm-cancel') {
    confirmDialog(
      'cancel-transfer',
      id,
      'Cancel this transfer?',
      'Remaining files will not be sent. Already completed files are not removed.',
      'Cancel transfer',
    );
    return;
  }
  if (a === 'cancel-transfer' || a === 'retry-transfer') {
    await action(a === 'cancel-transfer' ? 'cancel' : 'retry', { id });
    closeDialog();
    await refresh(true);
    good(a === 'cancel-transfer' ? 'Transfer canceled.' : 'Retry requested.');
    return;
  }
  if (a === 'choose-folder') {
    await chooseFolder(b);
    return;
  }
  if (a === 'review-preview-limit') {
    const msg = previewFailures.get(id);
    if (!msg) throw Error('No saved limit result. Preview again.');
    comparisonErrorDialog(id, msg);
    return;
  }
  if (a === 'profile-scope') {
    profileScopeDialog(id);
    return;
  }
  if (a === 'new-profile') {
    profileDialog();
    return;
  }
  if (a === 'remove-profile') {
    confirmDialog(
      'drop-profile',
      id,
      'Remove this folder link?',
      'The link and future synchronization authorization will be removed. Files are not deleted by removing this link.',
      'Remove link',
    );
    return;
  }
  if (a === 'drop-profile') {
    await action('removeProfile', { id });
    closeDialog();
    await refresh(true);
    good('Folder link removed.');
    return;
  }
  if (a === 'auto-policy') {
    autoPolicyDialog(id);
    return;
  }
  if (a === 'check-auto') {
    await action('checkAuto', { profileId: id });
    await refresh(true);
    updateAutoStatus();
    good('Background check requested. See the status for this link.');
    return;
  }
  if (a === 'review-archive') {
    reviewArchive(Number(b.dataset.index));
    return;
  }
  if (a === 'keep-local-copy') {
    archiveRequest = null;
    if (preview) showPreview();
    else closeDialog();
    return;
  }
  if (a === 'commit-archive') {
    await doArchive();
    return;
  }
  if (a === 'archived-versions') {
    await listVersions(id, b.dataset.path);
    return;
  }
  if (a === 'preview-sync') {
    await getPreview(id);
    return;
  }
  if (a === 'plan-prev' || a === 'plan-next') {
    planPage += a === 'plan-prev' ? -1 : 1;
    if (preview?.mode === 'incoming') showIncomingPreview();
    else showPreview();
    return;
  }
  if (a === 'apply-sync') {
    if (!preview || preview.id !== id || !b.dataset.plan)
      throw Error('This preview is no longer available. Compare the folders again.');
    if ($('#confirm-plan') && !$('#confirm-plan').checked)
      throw Error('Review the conflict or deletion actions before applying.');
    const r = await action('applySync', { id, planId: b.dataset.plan });
    await refresh(true);
    openDialog(
      'queued-sync',
      'Changes queued for review',
      '<div class="preview-stat"><div><b>' +
        Number(r.outgoing || 0) +
        '</b><small>outgoing files</small></div><div><b>' +
        Number(r.incoming || 0) +
        '</b><small>incoming files</small></div><div><b>0</b><small>auto-deletes</small></div></div>',
      {
        kicker: 'Folder links / Transfer',
        lead: 'Accept the resulting offers on the receiving device. A completed download is staged privately until its folder update is reviewed and applied.',
        foot:
          btn('View activity', 'view-activity', 'primary', 'right') +
          btn('Done', 'close', 'secondary'),
      },
    );
    return;
  }
  if (a === 'ios-files') {
    openIOSFiles(S, window, id);
    return;
  }
  if (a === 'android-export' || a === 'android-method') {
    await nativeMethod(a === 'android-export' ? 'exportInbox' : id);
    return;
  }
}
document.addEventListener('change', (e) => {
  if (e.target?.matches?.('#policy-form input')) updateAutoForm();
});
document.addEventListener('click', async (e) => {
  const nav = e.target.closest('[data-nav]');
  if (nav) {
    e.preventDefault();
    const v = nav.dataset.nav;
    if (location.hash === '#' + v) navigate(v);
    else location.hash = v;
    return;
  }
  if (e.target.closest('#settings')) {
    triggerFocus = $('#settings');
    if (S) settingsDialog();
    else good('Wait for the local service to connect.');
    return;
  }
  const b = e.target.closest('[data-action]');
  if (!b || b.disabled) return;
  if (!modal.open) triggerFocus = dataKey(b) || b;
  const before = b.disabled;
  try {
    // Disable only the invoked control while its own request is in flight.
    if (
      ![
        'close',
        'pick-files',
        'pick-folder',
        'read-qr',
        'filter',
        'clear-files',
        'remove-file',
        'plan-prev',
        'plan-next',
      ].includes(b.dataset.action)
    )
      b.disabled = true;
    if (modal.open && $('.form-error', panel)) $('.form-error', panel).textContent = '';
    await runAction(b);
  } catch (er) {
    if (er?.partial && !showPartialError(er)) err(safeMessage(er));
    else if (!er?.partial) err(safeMessage(er));
  } finally {
    if (b.isConnected && !before && !['apply-sync', 'approve-pair'].includes(b.dataset.action))
      b.disabled =
        b.dataset.action === 'version-repair' && $('#confirm-linked-restore')
          ? !$('#confirm-linked-restore').checked
          : false;
    else if (b.isConnected && b.dataset.action === 'approve-pair')
      b.disabled = !$('#confirm-fingerprint')?.checked;
    else if (b.isConnected && b.dataset.action === 'apply-sync')
      b.disabled = !!$('#confirm-plan') && !$('#confirm-plan').checked;
  }
});
document.addEventListener('input', (e) => {
  if (['profile-name', 'profile-peer', 'profile-root', 'profile-exclusions'].includes(e.target.id))
    resetProfileConsent();
  if (e.target.id === 'ledger-search') {
    ledgerQuery = e.target.value;
    ledgerPage = 0;
    clearTimeout(ledgerDebounce);
    ledgerDebounce = setTimeout(() => {
      if (current === 'activity') {
        updateLedgerSearch();
        render();
      }
    }, 140);
  }
});
document.addEventListener('change', (e) => {
  const t = e.target;
  if (t.id === 'profile-grant') {
    const submit = $('#profile-form button[type=submit]');
    if (submit) submit.disabled = !t.checked;
    return;
  }
  if (t.id === 'profile-peer') resetProfileConsent();
  if (t.id === 'recipient') {
    selected = t.value;
    render();
    return;
  }
  if (t.id === 'confirm-inviter-fingerprint') {
    const q = $('#join-confirm-form button[type=submit]');
    if (q) q.disabled = !t.checked;
    return;
  }
  if (t.id === 'confirm-fingerprint') {
    const q = $('[data-action="approve-pair"]', panel);
    if (q) q.disabled = !t.checked;
    return;
  }
  if (t.id === 'recovery-consent') {
    const q = $('#local-recovery-form button[type=submit]');
    if (q) q.disabled = !t.checked;
    return;
  }
  if (t.id === 'confirm-linked-restore') {
    const q = $('#restore-form button[type=submit]') || $('[data-action=version-repair]', panel);
    if (q) q.disabled = !t.checked;
    return;
  }
  if (t.id === 'confirm-archive') {
    const q = $('[data-action=commit-archive]', panel);
    if (q) q.disabled = !t.checked;
    return;
  }
  if (t.id === 'confirm-commit') {
    updateIncomingChecks();
    return;
  }
  if (t.id === 'confirm-plan') {
    const q = $('[data-action="apply-sync"]', panel);
    if (q && q.dataset.plan) q.disabled = !t.checked;
    return;
  }
  if (t.id === 'file-input' || t.id === 'folder-input') {
    if (!staging)
      acceptSelection([...t.files].map((f) => ({ file: f, path: f.webkitRelativePath || f.name })));
    t.value = '';
    nativeMetadata();
    return;
  }
  if (t.id === 'qr-input' || t.id === 'qr-camera-input') {
    const f = t.files[0];
    t.value = '';
    const area = $('#join-payload'),
      operation = decodeQR(f),
      attempt = qrDecodeAttempt;
    operation.catch((er) => {
      if (attempt === qrDecodeAttempt && area?.isConnected && activeDialog === 'join')
        err(safeMessage(er));
    });
  }
});
document.addEventListener('submit', async (e) => {
  const f = e.target;
  if (
    ![
      'join-form',
      'join-confirm-form',
      'address-form',
      'settings-form',
      'policy-form',
      'profile-form',
      'version-form',
      'restore-form',
      'local-recovery-form',
    ].includes(f.id)
  )
    return;
  e.preventDefault();
  if (!f.reportValidity()) return;
  const b = $('button[type="submit"]', f);
  if (b?.disabled) return;
  if (b) b.disabled = true;
  const msg = $('.form-error', panel);
  if (msg) msg.textContent = '';
  try {
    if (f.id === 'policy-form') await setAutoPolicy(f);
    if (f.id === 'join-form') await inspectInvitation(f);
    if (f.id === 'join-confirm-form') await requestPair(f);
    if (f.id === 'local-recovery-form') await startLocalRecovery(f);
    if (f.id === 'version-form')
      await listVersions(
        f.dataset.id,
        $('#version-path', f).value,
        f.dataset.localRecovery === 'true',
      );
    if (f.id === 'restore-form') await doRestore($('#restore-target', f).value);
    if (f.id === 'address-form') {
      await action('updateAddress', {
        peerId: f.dataset.id,
        address: $('#peer-address', f).value.trim(),
      });
      closeDialog();
      await refresh(true);
      good('Local peer address updated.');
    }
    if (f.id === 'settings-form') {
      const data = {
        deviceName: $('#pref-name', f).value.trim(),
        discovery: ios() ? false : $('#pref-discovery', f).checked,
        theme: $('#pref-theme', f).value,
      };
      if (!data.deviceName) throw Error('Give this device a recognizable name.');
      if ($('#pref-limit', f)) {
        const val = Number($('#pref-limit', f).value);
        if (!Number.isSafeInteger(val) || val < 0 || val > 100000 || (val > 0 && val < 64))
          throw Error('Use 0 for unlimited, or a whole number from 64 to 100,000 KiB/s.');
        data.sendLimitKiB = val;
      }
      if ($('#pref-root', f)?.value) data.receiveRoot = $('#pref-root', f).value;
      await action('settings', data);
      closeDialog();
      await refresh(true);
      good('Preferences saved.');
    }
    if (f.id === 'profile-form') {
      const peerId = $('#profile-peer', f).value,
        name = $('#profile-name', f).value.trim(),
        root = $('#profile-root', f)?.value || '';
      if (!name || !peerId || (!root && !mobile()))
        throw Error('Choose a trusted peer, a folder and a link name.');
      if (!$('#profile-grant', f).checked)
        throw Error('Confirm folder access before creating a link.');
      const rules = $('#profile-exclusions', f);
      await action('addProfile', {
        peerId,
        name,
        root,
        ...(rules ? { exclusions: parseExclusions(rules.value) } : {}),
      });
      closeDialog();
      await refresh(true);
      good('Folder link created. Preview before applying changes.');
    }
  } catch (er) {
    err(safeMessage(er));
  } finally {
    if (b?.isConnected)
      b.disabled =
        f.id === 'join-confirm-form'
          ? !$('#confirm-inviter-fingerprint', f)?.checked
          : f.id === 'restore-form' && $('#confirm-linked-restore', f)
            ? !$('#confirm-linked-restore', f).checked
            : false;
  }
});
main.addEventListener('dragover', (e) => {
  const z = e.target.closest('#drop');
  if (!z || staging) return;
  e.preventDefault();
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
  z.classList.add('over');
});
main.addEventListener('dragleave', (e) => {
  const z = e.target.closest('#drop');
  if (z && !z.contains(e.relatedTarget)) z.classList.remove('over');
});
main.addEventListener('drop', async (e) => {
  const z = e.target.closest('#drop');
  if (!z || staging) return;
  e.preventDefault();
  z.classList.remove('over');
  try {
    await readDrop(e.dataTransfer);
  } catch (er) {
    err(safeMessage(er));
  }
});
for (const k of ['dragover', 'drop'])
  window.addEventListener(k, (e) => {
    if (e.dataTransfer?.types?.includes('Files')) e.preventDefault();
  });
window.addEventListener('hashchange', () =>
  navigate(Object.hasOwn(views, location.hash.slice(1)) ? location.hash.slice(1) : 'desk'),
);
document.addEventListener('keydown', (e) => {
  if (modal.open || quitting || !S) return;
  const c = shortcutCommand(e);
  if (!c) return;
  e.preventDefault();
  if (c.kind === 'preferences') {
    triggerFocus = $('#settings');
    settingsDialog();
    return;
  }
  const v = c.kind === 'find' ? 'activity' : c.value;
  if (location.hash !== '#' + v) {
    history.pushState(null, '', '#' + v);
  }
  navigate(v);
  if (c.kind === 'find') {
    const q = $('#ledger-search');
    if (q) q.focus();
    else good('There are no transfers to search yet.');
  }
});
// Native Android Back dismisses foreground work before the Activity can exit.
window.OfflineBridgeBack = () => {
  if (modal.open) {
    closeDialog();
    return true;
  }
  if (current !== 'desk') {
    history.replaceState(null, '', '#desk');
    navigate('desk');
    return true;
  }
  return false;
};
window.addEventListener('offlinebridge-shared-files', () => nativeMetadata());
window.addEventListener('offlinebridge-native-ready', () => {
  nativeMetadata();
  render();
  refresh(true);
});
document.addEventListener('visibilitychange', () => {
  if (document.hidden && cameraSession) {
    stopCamera();
    if (activeDialog === 'camera') {
      joinDialog();
      err('Scanner stopped when the app was hidden.');
    }
  }
  if (!document.hidden) {
    nativeMetadata();
    refresh(true);
  }
});
let timer;
async function tick() {
  if (quitting) return;
  if (!document.hidden) await refresh();
  if (!quitting)
    timer = setTimeout(
      tick,
      statePollDelay({
        hidden: document.hidden,
        connected,
        staging,
        pairing: !!(incomingReq().length || outboundReq().length),
        modalOpen: modal.open,
        transfers: actRows(),
      }),
    );
}
window.addEventListener('pagehide', () => {
  stopCamera();
  clearTimeout(timer);
  stageController?.abort();
});
window.addEventListener('pageshow', (e) => {
  if (e.persisted) {
    clearTimeout(timer);
    tick();
  }
});
nativeMetadata();
installNativeIcons();
renderNav();
title();
tick();

function outboundPanel() {
  const list = outboundReq();
  if (!list.length) return '';
  return (
    '<section class="panel stack"><div class="panel-body"><div class="panel-heading"><div><h2>Pairing requests</h2><p>Trust is established only after the other device approves.</p></div></div>' +
    list
      .map(
        (r) =>
          '<div class="device-row"><span class="avatar">' +
          icon('link') +
          '</span><div class="row-copy"><b class="row-title">' +
          esc(r.name || shortId(r.id)) +
          '</b><span class="row-desc">' +
          esc(
            r.status === 'failed'
              ? 'Connection failed. Check the address and use a fresh invite.'
              : r.status === 'rejected'
                ? 'Declined by the other device.'
                : r.status === 'connecting'
                  ? 'Connecting to the inviting device…'
                  : 'Waiting for approval on the inviting device.',
          ) +
          '</span></div>' +
          btn(
            r.status === 'failed' || r.status === 'rejected' ? 'Dismiss' : 'Cancel',
            'dismiss-pair',
            'text compact',
            'x',
            idAttr(r.id),
          ) +
          '</div>',
      )
      .join('') +
    '</div></section>'
  );
}
function inviteAddressPicker(inv) {
  const raw = array(S?.self?.addresses);
  const routes = raw.filter((a) => !/^127\.|^\[::1\]/.test(a));
  const addresses = routes.length ? routes : raw;
  if (!routes.length && raw.length)
    return '<p class="note warning section-gap">This process advertises only a loopback address. Other physical devices cannot reach it. Use the same Wi-Fi or hotspot and a local network address.</p>';
  if (addresses.length < 2) return '';
  return (
    '<label class="field section-gap">Invitation address<select id="invite-address">' +
    addresses
      .map(
        (a) =>
          '<option value="' +
          esc(a) +
          '" ' +
          (a === inv.address ? 'selected' : '') +
          '>' +
          esc(a) +
          '</option>',
      )
      .join('') +
    '</select><small>If a VPN or second adapter is active, choose the address on your peer’s Wi-Fi, then generate a new invitation.</small></label>'
  );
}
function syncReviewPanel() {
  const offers = needReview();
  if (!offers.length) return '';
  return (
    '<section class="panel stack"><div class="panel-body"><div class="panel-heading"><div><h2>Folder updates to review</h2><p>Bytes have arrived in private staging. Review file destinations before applying them to your folder.</p></div><span class="count">' +
    offers.length +
    '</span></div>' +
    offers
      .map(
        (o) =>
          '<div class="offer-row"><span class="avatar mine">' +
          icon('review') +
          '</span><div class="row-copy"><strong class="row-title">' +
          esc(o.profile) +
          '</strong><span class="row-desc">' +
          esc(
            plural(fileCount(o), 'file') +
              ' · ' +
              bytes(progress(o).size) +
              ' from ' +
              device(o.peerId).name,
          ) +
          '</span></div>' +
          btn('Review update', 'review-incoming', 'primary compact', 'review', idAttr(o.id)) +
          '</div>',
      )
      .join('') +
    '</div></section>'
  );
}
function stageManagement() {
  const { count, size } = stageStats(S);
  if (!count) return '';
  return (
    '<details class="section-gap"><summary>Temporary copies · ' +
    esc(bytes(size)) +
    '</summary><p>' +
    esc(plural(count, 'private local copy', 'private local copies')) +
    ' prepared for sending. Removing a temporary copy does not affect the original. Copies for active or resumable transfers are kept.</p><div class="actions">' +
    btn('Review temporary copies', 'manage-stage', 'secondary compact', 'review') +
    btn('Clear finished copies…', 'confirm-clear-stage', 'secondary compact', 'trash') +
    '</div></details>'
  );
}
function manageStage() {
  const files = array(S?.staged);
  openDialog('manage-stage', 'Temporary copies', '<div id="stage-list"></div>', {
    kicker: 'Device storage / Private copies',
    lead: 'Review prepared files by name, size and hash. Removing a copy does not touch the original; the service refuses removal if an active or resumable transfer needs it.',
    foot: btn('Done', 'close', 'primary', 'check'),
  });
  if (S?.capabilities?.stagedPaging) {
    disposeStagePages = mountStagedPages(
      $('#stage-list'),
      (params, signal) => api.action('stagedPage', params, { signal }),
      async (f) => {
        const msg = $('.form-error', panel);
        if (msg) msg.textContent = '';
        await action('discardStage', { id: f.id });
        await refresh(true);
        good('Temporary copy removed.');
      },
      (e) => err(safeMessage(e)),
      () => {
        const msg = $('.form-error', panel);
        if (msg) msg.textContent = '';
      },
    );
    return;
  }
  mountFiles(
    $('#stage-list'),
    files,
    {},
    {
      label: 'Private temporary copies',
      removeLabel: 'Remove temporary copy',
      removeAria: (f) => 'Remove temporary copy of ' + f.path,
      onRemove: async (f) => {
        await action('discardStage', { id: f.id });
        await refresh(true);
        good('Temporary copy removed.');
        return true;
      },
      onError: (e) => err(safeMessage(e)),
    },
  );
}
function stopCamera() {
  const session = cameraSession;
  if (!session) return;
  cameraSession = null;
  clearTimeout(session.timer);
  for (const t of session.stream?.getTracks() || []) t.stop();
  if (session.video) session.video.srcObject = null;
}
async function startCamera() {
  if (!navigator.mediaDevices?.getUserMedia)
    throw Error(
      'A camera is not available here. Choose a QR image or paste an invitation instead.',
    );
  openDialog(
    'camera',
    'Scan the invitation',
    '<video id="camera-feed" class="cam-video" playsinline muted aria-label="Local QR scanner camera preview"></video><p id="camera-status" class="micro section-gap" aria-live="polite">Requesting camera access…</p>',
    {
      kicker: 'Pairing / Local scanner',
      lead: 'Point your camera at the other device’s pairing QR. Frames are read on this device only. The camera stops after scanning, canceling or one minute.',
      foot: btn('Use an image or paste', 'join', 'secondary', 'image'),
    },
  );
  const sess = { stream: null, video: $('#camera-feed'), timer: 0 };
  cameraSession = sess;
  try {
    await import('./vendor/jsqr.js');
    const stream = await navigator.mediaDevices.getUserMedia({
      video: {
        facingMode: { ideal: 'environment' },
        width: { ideal: 900 },
        height: { ideal: 720 },
      },
      audio: false,
    });
    if (cameraSession !== sess || activeDialog !== 'camera') {
      stream.getTracks().forEach((t) => t.stop());
      return;
    }
    sess.stream = stream;
    sess.video.srcObject = stream;
    await sess.video.play();
    const canvas = document.createElement('canvas');
    const ctx = canvas.getContext('2d', { willReadFrequently: true });
    const start = performance.now();
    const status = $('#camera-status');
    status.textContent = 'Scanning for an OfflineBridge invitation…';
    const tick = () => {
      if (cameraSession !== sess || !modal.open || activeDialog !== 'camera') {
        stopCamera();
        return;
      }
      if (document.hidden || performance.now() - start > 60000) {
        stopCamera();
        joinDialog();
        err('Camera stopped. Choose a QR image or paste an invitation.');
        return;
      }
      const v = sess.video;
      if (v.readyState >= 2 && v.videoWidth && v.videoHeight) {
        const scale = Math.min(1, 800 / Math.max(v.videoHeight, v.videoWidth));
        canvas.width = Math.round(v.videoWidth * scale);
        canvas.height = Math.round(v.videoHeight * scale);
        ctx.drawImage(v, 0, 0, canvas.width, canvas.height);
        const b = ctx.getImageData(0, 0, canvas.width, canvas.height);
        const q = window.jsQR(b.data, b.width, b.height, { inversionAttempts: 'dontInvert' });
        if (q?.data) {
          try {
            rawInvitationText(q.data);
            if (!q.data.trimStart().startsWith('{')) throw Error('Not invitation text');
            stopCamera();
            joinDialog();
            $('#join-payload').value = q.data;
            $('#join-payload').focus();
            good('Invitation scanned. Select Review invitation to inspect its identity.');
            return;
          } catch {
            status.textContent = 'That code is not a current OfflineBridge invitation.';
          }
        }
      }
      sess.timer = setTimeout(tick, 240);
    };
    tick();
  } catch (e) {
    const active = cameraSession === sess;
    stopCamera();
    if (active && modal.open) {
      joinDialog();
      err(
        e.name === 'NotAllowedError'
          ? 'Camera permission was not granted. Choose a QR image or paste the invitation instead.'
          : 'Camera unavailable. Choose a QR image or paste the invitation instead.',
      );
    }
  }
}
// The server gives every new folder grant a fresh ID and never mutates that
// grant's selected root, share name or peer. Check the snapshot anyway: an
// inconsistent/stale local view must not label a plan with another destination.
function incomingDestinationCurrent(expected, id) {
  if (!expected) return false;
  const p = array(S?.profiles).find((x) => x.id === expected.id);
  const o = array(S?.offers).find((x) => x.id === id);
  return !!p && p.enabled !== false && p.root === expected.root && p.name === expected.name &&
    p.peerId === expected.peerId && p.remoteGrantId === expected.remoteGrantId &&
    p.filterDigest === expected.filterDigest && o?.profileId === p.id && o.peerId === p.peerId;
}
async function incomingReview(id) {
  const offer = array(S?.offers).find((o) => o.id === id);
  const profile = array(S?.profiles).find((p) => p.id === offer?.profileId);
  const destination = profile && { ...profile };
  if (!incomingDestinationCurrent(destination, id))
    throw Error('The reviewed update no longer belongs to an active folder link. Refresh the current folder links.');
  preview = null;
  openDialog(
    'incoming-load',
    'Checking received files',
    '<p class="boot"><span class="loader"></span> Preparing a safe folder preview…</p>',
    { kicker: 'Folder links / Received' },
  );
  // A closed/reopened dialog can have the same kind but concern another
  // receipt. Capture this specific DOM instance, never just its kind.
  const request = $('.dialog-body', panel);
  const current = () => modal.open && activeDialog === 'incoming-load' && request?.isConnected;
  try {
    const r = await action('reviewIncoming', { id });
    if (!current()) return;
    if (r?.offerId !== id || r?.profileId !== destination.id || !r?.planId)
      throw Error('The received update does not match the selected folder link. Review it again.');
    if (!incomingDestinationCurrent(destination, id))
      throw Error('The selected folder link or receipt changed while reviewing. Review it again.');
    const entries = array(r.incoming);
    preview = { ...r, id, mode: 'incoming', decisions: new Map(), destination };
    planPage = 0;
    showIncomingPreview(entries);
  } catch (e) {
    if (current())
      openDialog(
        'incoming-error',
        'Couldn’t prepare the update',
        '<p class="note error">' + esc(safeMessage(e)) + '</p>',
        { kicker: 'Folder links / Received', foot: btn('Close', 'close', 'secondary') },
      );
  }
}
function showIncomingPreview(rows = array(preview?.incoming)) {
  const r = preview;
  if (!r) return;
  const max = 32,
    pages = Math.max(1, Math.ceil(rows.length / max));
  planPage = Math.max(0, Math.min(planPage, pages - 1));
  const actionable = rows.filter((x) => writesFor(x, r.decisions)),
    risky = rows.some(
      (x) => x.kind === 'conflict' || x.kind === 'replace' || choicesFor(x).length > 1,
    );
  const segments = rows
    .slice(planPage * max, (planPage + 1) * max)
    .map(
      (x, j) =>
        '<div class="plan-line">' +
        badge(
          x.kind || 'change',
          x.kind === 'replace' || x.kind === 'conflict' ? 'wait' : 'neutral',
        ) +
        '<div class="row-copy"><span class="uppercase-label">Reviewed path</span><b '+exactPathAttrs(effectiveDestination(x,r.decisions),'row-title')+' data-destination-index="' +
        (planPage * max + j) +
        '">' +
        esc(effectiveDestination(x, r.decisions)) +
        '</b><span class="row-desc" data-reason-index="' +
        (planPage * max + j) +
        '">' +
        esc(effectiveReason(x, r.decisions)) +
        '</span><span class="micro">' +
        esc(bytes(x.file?.size || 0)) +
        '</span>' +
        conflictControls(x, planPage * max + j, r.decisions) +
        '</div></div>',
    )
    .join('');
  const destination = r.destination;
  openDialog(
    'incoming-preview',
    'Apply received files?',
    '<div class="note" id="incoming-destination"><span class="uppercase-label">Destination on this device</span>' +
      '<strong class="row-title">' + esc(destination.name) + '</strong>' +
      '<span ' + exactPathAttrs(destination.root, 'row-desc') + '>' + esc(destination.root) + '</span>' +
      '<span class="micro">From ' + esc(device(destination.peerId).name) + '</span></div>' +
    '<p class="micro section-gap" id="incoming-counts" aria-live="polite">' +
      esc(
        plural(actionable.length, 'write') +
          ' · ' +
          plural(rows.length - actionable.length, 'file skipped', 'files skipped'),
      ) +
      '</p><div data-scroll-region="Reviewed incoming file changes" class="plan-list ' +
      (rows.length === 1 ? 'single-plan' : '') +
      '">' +
      segments +
      '</div>' +
      (pages > 1
        ? '<div class="spread">' +
          btn('Previous', 'plan-prev', 'text compact', '', planPage ? '' : 'disabled') +
          '<span class="micro">' +
          (planPage + 1) +
          ' of ' +
          pages +
          '</span>' +
          btn('Next', 'plan-next', 'text compact', '', planPage + 1 < pages ? '' : 'disabled') +
          '</div>'
        : '') +
      (risky
        ? '<label class="toggle section-gap"><input id="confirm-commit" type="checkbox"><span>I checked the paths and resolutions.</span></label>'
        : '') +
      '<div id="override-consent" ' +
      (r.decisions.size ? '' : 'hidden') +
      '><label class="toggle section-gap"><input type="checkbox" id="confirm-override"><span>Allow my non-default choices at the original paths. Keep prior bytes when replacing a file.</span></label></div>',
    {
      kicker: 'Folder links / Apply received update',
      lead: 'Review each destination. By default, independent edits stay separate and deleted originals stay deleted.',
      foot:
        btn('Not now', 'close', 'secondary') +
        btn(
          actionable.length ? 'Apply received update' : 'Mark reviewed',
          'commit-incoming',
          'primary',
          'check',
          idAttr(r.offerId || r.id) + ' ' + (risky ? 'disabled' : ''),
        ),
    },
  );
}
function updateIncomingChecks() {
  if (preview?.mode !== 'incoming') return;
  const b = $('[data-action=commit-incoming]', panel),
    base = $('#confirm-commit'),
    extra = $('#confirm-override');
  if (b) b.disabled = !!(base && !base.checked) || (preview.decisions.size > 0 && !extra?.checked);
  const rows = array(preview.incoming),
    writes = rows.filter((x) => writesFor(x, preview.decisions)).length;
  const counts = $('#incoming-counts');
  if (counts)
    counts.textContent =
      plural(writes, 'write') +
      ' · ' +
      plural(rows.length - writes, 'file skipped', 'files skipped');
  if (b) b.lastChild.textContent = writes ? 'Apply received update' : 'Mark reviewed';
  if ($('#override-consent')) $('#override-consent').hidden = !preview.decisions.size;
}
document.addEventListener('change', (e) => {
  const el = e.target;
  if (el?.matches?.('select[data-resolution-index]') && preview?.mode === 'incoming') {
    const i = Number(el.dataset.resolutionIndex),
      row = array(preview.incoming)[i];
    if (!row || !selectChoice(row, el.value, preview.decisions)) return;
    const note = panel.querySelector('[data-resolution-note="' + i + '"]');
    if (note) note.textContent = decisionNote(row, selectedChoice(row, preview.decisions));
    const dest = panel.querySelector('[data-destination-index="' + i + '"]'),
      why = panel.querySelector('[data-reason-index="' + i + '"]');
    if (dest) decorateExactPath(dest,effectiveDestination(row, preview.decisions));
    if (why) why.textContent = effectiveReason(row, preview.decisions);
    const base = $('#confirm-commit'),
      extra = $('#confirm-override');
    if (base) base.checked = false;
    if (extra) extra.checked = false;
    updateIncomingChecks();
  }
  if (el.id === 'confirm-override') updateIncomingChecks();
});
function showPartialError(e) {
  if (!modal.open || !preview || !['queue', 'commit'].includes(e.partial?.kind)) return false;
  const p = e.partial,
    isCommit = p.kind === 'commit',
    id = isCommit ? preview.offerId || preview.id : preview.id;
  const summary = isCommit
    ? plural(p.applied, 'file applied', 'files applied') +
      ', ' +
      p.skipped +
      ' skipped, ' +
      plural(p.versions, 'version retained', 'versions retained')
    : plural(p.sent, 'outgoing batch') +
      ' and ' +
      plural(p.pulled, 'incoming batch') +
      ' confirmed; intended file counts are not a receipt.';
  openDialog(
    'partial',
    'Not all changes completed',
    '<p class="note warning">' + esc(e.message) + '</p><p class="micro">' + esc(summary) + '</p>',
    {
      kicker: 'Folder links / Partial result',
      lead: 'Previously confirmed changes may already exist. Check Activity and review the current files before continuing; do not resend the old plan.',
      foot:
        btn('View activity', 'view-activity', 'secondary', 'activity') +
        btn(
          'Review remaining changes',
          isCommit ? 'review-incoming' : 'preview-sync',
          'primary',
          'review',
          idAttr(id),
        ),
    },
  );
  refresh(true);
  return true;
}
async function commitIncoming() {
  if (!preview?.planId || !preview?.profileId || !incomingDestinationCurrent(preview.destination, preview.id))
    throw Error('Review the current update and its destination again.');
  if ($('#confirm-commit') && !$('#confirm-commit').checked)
    throw Error('Review the affected paths before applying.');
  const extra = preview.decisions?.size > 0;
  if (extra && !$('#confirm-override')?.checked)
    throw Error('Confirm non-default file resolutions before applying.');
  const r = await action('commitIncoming', {
    profileId: preview.profileId,
    planId: preview.planId,
    ...(extra ? { choices: Object.fromEntries(preview.decisions), confirmConflict: true } : {}),
  });
  await refresh(true);
  openDialog(
    'applied',
    'Folder update applied',
    '<div class="preview-stat"><div><b>' +
      array(r.applied).length +
      '</b><small>applied files</small></div><div><b>' +
      array(r.skipped).length +
      '</b><small>identical, skipped</small></div><div><b>' +
      array(r.versions).length +
      '</b><small>versions retained</small></div></div>',
    {
      kicker: 'Folder links / Receipt',
      lead: 'The local service confirmed the listed results. Use Versions on this link to recover previous content under a new name.',
      foot: btn('Done', 'close', 'primary', 'check'),
    },
  );
}
function localRecoverySection(inPrefs = false) {
  if (!S?.capabilities?.localRecovery) return '';
  const control = btn('Recover versions from a folder', 'local-recovery', 'secondary', 'clock');
  return inPrefs
    ? '<details class="section-gap"><summary>Local-only version recovery</summary><p>Recover retained local versions even when a link or trusted peer has been removed. Opening recovery makes no peer request; existing folder links may include restored files later.</p>' +
        control +
        '</details>'
    : '<section class="panel stack"><div class="panel-body spread local-recovery-panel"><div class="row-copy"><h3>Local-only version recovery</h3><p class="row-desc">Recover retained copies even without a linked or trusted device.</p></div>' +
        control +
        '</div></section>';
}
function releaseLocalRecovery() {
  const grant = localRecoveryGrant;
  localRecoveryGrant = null;
  if (grant) void api.action('closeLocalRecovery', { recoveryId: grant.id }).catch(() => {});
}
function startRecoveryDialog() {
  if (!S?.capabilities?.localRecovery)
    throw Error('Local-only recovery is unavailable in this build.');
  openDialog('local-recovery', 'Recover versions from a folder', localRecoveryForm(ios() ? 'ios' : mobile()), {
    kicker: 'This device / Local-only recovery',
    lead: 'Recovery itself makes no peer request and does not reconnect a peer. Existing folder links may include restored files later. Choose the original versioned folder.',
  });
}
async function startLocalRecovery(form) {
  if (!$('#recovery-consent', form)?.checked)
    throw Error('Confirm the temporary local recovery selection first.');
  const root = mobile() ? '' : $('#recovery-root', form)?.value;
  if (!mobile() && !root) throw Error('Choose the original folder.');
  const result = await action('startLocalRecovery', mobile() ? {} : { root });
  if (!result?.id || !result.folder)
    throw Error('The local service did not authorize a recovery folder.');
  if (!modal.open || activeDialog !== 'local-recovery' || !form.isConnected) {
    void api.action('closeLocalRecovery', { recoveryId: result.id }).catch(() => {});
    return;
  }
  releaseLocalRecovery();
  localRecoveryGrant = result;
  versionDialog(result.id, true);
}
function versionDialog(id, local = false) {
  const scope = recoveryScope(id, local, localRecoveryGrant);
  const p = local ? null : array(S.profiles).find((x) => x.id === id);
  if (!local && !p) throw Error('Folder link is no longer available.');
  if(!local&&p.enabled===false)throw Error('This linked grant is disabled. Use Recover versions from a folder to explicitly select the original local folder.');
  const candidates = local
    ? []
    : [
        ...new Set(
          array(S.offers)
            .filter((o) => o.profile === p.name && o.peerId === p.peerId)
            .flatMap((o) => array(o.files).map((f) => f.path)),
        ),
      ].slice(0, 100);
  openDialog(
    'versions',
    'Version recovery',
    (local ? recoveryFolderNote(localRecoveryGrant) : '') +
      '<div id="version-inventory"></div><details class="section-gap" id="exact-version-path" open><summary>Look up an exact path</summary><form id="version-form" class="form-stack" ' +
      recoveryAttrs(id, local) +
      '><label class="field">File path inside ' +
      esc(local ? 'selected local folder' : p.name) +
      '<input list="recent-paths" id="version-path" required maxlength="1024" placeholder="e.g. notes/week-one.md" autocomplete="off" spellcheck="false"><small>Use the original relative path, not a drive or system path.</small></label><datalist id="recent-paths">' +
      candidates.map((c) => '<option value="' + esc(c) + '"></option>').join('') +
      '</datalist><button type="submit" class="btn primary">' +
      icon('clock') +
      'Find retained versions</button></form></details>',
    {
      kicker: local ? 'Local-only recovery' : 'Folder links / Recovery',
      localScope: local,
      foot: local ? chooseRecoveryAgain() + btn('Done', 'close', 'primary') : undefined,
      lead: 'Recover to a new filename without overwriting current work. Private recovery files are excluded from sync and remain until you explicitly forget a settled version. On Windows their dot-prefixed names may be visible in the folder.',
    },
  );
  disposeVersionInventory = mountVersionInventory(
    $('#version-inventory'),
    (args, signal) => api.action('historyPaths', { ...scope, ...args }, { signal }),
    (path) => listVersions(id,path,local),
    (e)=>err(safeMessage(local?recoveryError(e):e)),{local}
  );
}
async function listVersions(id, path, local = false) {
  if (!safeRelPath(path))
    throw Error('Use a portable relative path inside this link, such as notes/outline.md.');
  const prior = $('.dialog-body', panel);
  let result;
  try {
    result = await action('listVersions', {
      ...recoveryScope(id, local, localRecoveryGrant),
      path,
    });
  } catch (e) {
    throw local ? recoveryError(e) : e;
  }
  if (!modal.open || !prior?.isConnected) return;
  const rows = array(result.versions || result);
  const one = (v) => {
    const attrs =
      recoveryAttrs(id, local) +
      ' data-version="' +
      esc(v.id) +
      '" data-path="' +
      esc(path) +
      '" data-operation="' +
      (v.operation === 'archive' ? 'archive' : 'replace') +
      '"';
    const settled = v.committed === true || v.recovered === true;
    return (
      '<div class="version-row"><span class="avatar">' +
      icon('clock') +
      '</span><div class="row-copy"><strong class="row-title">' +
      esc(when(v.createdAt) || 'Retained version') +
      '</strong><span class="row-desc">' +
      esc(bytes(v.previous?.size ?? v.storedBytes ?? 0)) +
      ' · ' +
      esc(v.captured ? 'Previous bytes retained' : 'Record only; no captured bytes') +
      '</span><span class="micro">' +
      esc(
        v.recovered
          ? 'Interrupted write repaired'
          : v.committed
            ? v.operation === 'archive'
              ? 'Local copy archived'
              : 'Replacement committed'
            : 'Unsettled write · inspect recovery',
      ) +
      '</span></div><div class="actions">' +
      btn(
        'Recover…',
        'version-restore',
        'secondary compact',
        'receive',
        attrs + (v.captured ? '' : ' disabled'),
      ) +
      (settled
        ? btn('Forget…', 'confirm-version-forget', 'text compact', 'trash', attrs)
        : btn('Repair…', 'confirm-version-repair', 'text compact', 'refresh', attrs)) +
      '</div></div>'
    );
  };
  openDialog(
    'versions-list',
    'Retained versions',
    (local ? recoveryFolderNote(localRecoveryGrant) : '') +
      (rows.length
        ? '<div class="plan-list" data-scroll-region="Retained versions">' + rows.map(one).join('') + '</div>'
        : empt(
            'clock',
            'No retained versions',
            'No retained replacement or archive was found for this relative path.',
          )),
    {
      kicker: local ? 'Local-only recovery' : 'Folder links / Recovery',
      localScope: local,
      lead:path,leadExact:true,
      foot:
        (local ? chooseRecoveryAgain() : '') +
        btn('Look up another file', 'versions', 'secondary', 'clock', recoveryAttrs(id, local)) +
        btn('Done', 'close', 'primary'),
    },
  );
}
function confirmRestore(id, path, versionId, operation, local = false) {
  restoreRequest = { ...recoveryScope(id, local, localRecoveryGrant), path, versionId };
  const slash = path.lastIndexOf('/'),
    dot = path.lastIndexOf('.');
  const suffix = ' (recovered ' + new Date().toISOString().slice(0, 10) + ')';
  const suggestion =
    operation === 'archive'
      ? path
      : dot > slash + 1
        ? path.slice(0, dot) + suffix + path.slice(dot)
        : path + suffix;
  openDialog(
    'restore',
    'Recover a separate copy',
    (local ? recoveryFolderNote(localRecoveryGrant) : '') +
      '<form id="restore-form" class="form-stack"><label class="field">New path in this folder<input id="restore-target" required maxlength="1024" value="' +
      esc(suggestion) +
      '" autocomplete="off" spellcheck="false"><small>Choose an unused filename. Existing files will not be replaced.</small></label>' +
      (local ? linkedRestoreFields(localRecoveryGrant) : '') +
      '<button type="submit" class="btn primary" ' +
      (local && localRecoveryGrant?.autoMayShare ? 'disabled' : '') +
      '>' +
      icon('receive') +
      'Recover copy</button></form>',
    {
      kicker: local ? 'Local-only recovery' : 'Folder links / Recovery',
      localScope: local,
      foot: local ? chooseRecoveryAgain() : undefined,
      lead: 'The retained bytes are verified again before the copy is published.',
      focus: '#restore-target',
    },
  );
}
async function doRestore(targetPath) {
  if (!restoreRequest || !safeRelPath(targetPath))
    throw Error('Choose an unused, portable filename within this folder.');
  const local = !!restoreRequest.recoveryId;
  if (local) recoveryScope(restoreRequest.recoveryId, true, localRecoveryGrant);
  try {
    await action('restoreVersion', {
      ...restoreRequest,
      targetPath,
      ...(local
        ? linkedRestoreConsent(localRecoveryGrant, $('#confirm-linked-restore')?.checked)
        : {}),
    });
  } catch (e) {
    throw local ? recoveryError(e) : e;
  }
  closeDialog();
  await refresh(true);
  good('Recovered copy saved as ' + targetPath + '.');
}
function androidNativeMode() {
  const bridge = native();
  if (!mobile() || typeof bridge?.openNativeMode !== 'function') return '';
  return (
    '<details class="section-gap"><summary>Android interface</summary><p>The native transfer mode is optimized for Android transfer work. You can open the full workspace again from native mode. Switching may clear unsubmitted file selections; Android asks for confirmation before switching.</p>' +
    btn(
      'Open native transfer mode',
      'android-method',
      'secondary',
      'phone',
      idAttr('openNativeMode') + (staging || submittingOffer ? ' disabled' : ''),
    ) +
    (staging || submittingOffer
      ? '<p class="micro">Wait until file preparation finishes before switching.</p>'
      : '') +
    '</details>'
  );
}
function androidBackground() {
  const bridge = native();
  if (typeof bridge?.backgroundStatus !== 'function') return '';
  return (
    '<details class="section-gap"><summary>Background transfer on Android</summary><p>By default, keep OfflineBridge open during transfers. You can enable a visible ongoing notification while working in other apps. Android may still pause the app when idle, force-stopped or under battery restrictions.</p><p id="background-status" class="micro" aria-live="polite">' +
    esc(backgroundLabel(androidStatus.background)) +
    '</p><div class="actions">' +
    [
      ['backgroundStatus', 'Check status'],
      ['enableBackground', 'Enable notification'],
      ['disableBackground', 'Disable background'],
    ]
      .filter(([m]) => typeof bridge[m] === 'function')
      .map(([m, l]) => btn(l, 'android-method', 'secondary compact', '', idAttr(m)))
      .join('') +
    '</div></details>'
  );
}
function releaseInvitation() {
  if (!invite) return;
  invite = null;
  if (!connected || S?.capabilities?.cancelInvite === false) return;
  // Serialize cancellation with subsequent invitation generation. The token is
  // never logged or copied out of this local dialog.
  pendingInviteCancel = pendingInviteCancel
    .then(() => api.action('cancelInvite'))
    .catch(() => toast('Could not confirm invitation cancellation. It expires after two minutes.'));
}
function quitSection() {
  if (mobile() || !S?.capabilities?.canQuit) return '';
  return (
    '<div class="quit-zone"><div class="row-copy"><strong class="row-title">Local service</strong><span class="row-desc">Keeps running when you close the browser.</span></div>' +
    btn('Quit OfflineBridge…', 'confirm-quit', 'secondary compact', 'x') +
    '</div>'
  );
}
function speedField(s) {
  if (!S?.capabilities?.sendLimit) return '';
  return (
    '<label class="field">Send speed per transfer (KiB/s)<input id="pref-limit" type="number" min="0" max="100000" step="1" inputmode="numeric" value="' +
    esc(Number.isSafeInteger(s.sendLimitKiB) ? s.sendLimitKiB : 0) +
    '"><small>0 is unlimited. Or enter 64–100,000 KiB/s per outgoing transfer; simultaneous sends can use more in total. 1,024 KiB/s is 1 MiB/s.</small></label>'
  );
}
function desktopInbox() {
  if (mobile() || !S?.settings?.receiveRoot) return '';
  return (
    '<section class="panel stack"><div class="panel-body spread"><div class="row-copy"><h3>Default receive folder</h3><p class="row-desc">' +
    esc(S.settings.receiveRoot) +
    '</p><p class="micro">A per-offer destination may be different.</p></div><div class="actions">' +
    (S.capabilities.openInbox
      ? btn('Open inbox', 'open-inbox', 'secondary compact', 'folder')
      : '') +
    btn('Copy path', 'copy-inbox', 'secondary compact', 'copy') +
    '</div></div></section>'
  );
}
async function copyInbox() {
  const path = S?.settings?.receiveRoot;
  if (!path) return;
  try {
    await navigator.clipboard.writeText(path);
    good('Default receive folder path copied.');
  } catch {
    openDialog(
      'copy-path',
      'Receive folder',
      '<label class="field">Default folder path<input id="inbox-copy" readonly></label>',
      {
        kicker: 'Activity',
        lead: 'Use your device’s Copy command.',
        foot: btn('Done', 'close', 'primary'),
      },
    );
    const field = $('#inbox-copy');
    field.value = path;
    field.select();
  }
}

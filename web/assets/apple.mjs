// iOS exposes only three explicit, user-driven native file actions. The
// native handler independently verifies main-frame identity and origin.
export const isIOS = (state) =>
  String(state?.capabilities?.platform || state?.platform || '').toLowerCase() === 'ios';
export function iosFilesAvailable(state, host) {
  return isIOS(state) && state?.capabilities?.iosBridge === true &&
    typeof host?.webkit?.messageHandlers?.offlineBridgeFiles?.postMessage === 'function';
}
export function openIOSFiles(state, host, action) {
  if (!['inbox', 'workspace', 'import'].includes(action) || !iosFilesAvailable(state, host)) {
    throw Error('This iOS file action is unavailable.');
  }
  host.webkit.messageHandlers.offlineBridgeFiles.postMessage(action);
}

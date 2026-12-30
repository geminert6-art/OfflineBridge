// Deliberately avoid unmodified single-character shortcuts. All regular controls
// remain available by Tab/Enter/touch, even when an OS reserves these chords.
const routes = { Digit1: 'desk', Digit2: 'sync', Digit3: 'activity' };
export function shortcutCommand(e) {
  if (
    e.defaultPrevented ||
    e.repeat ||
    e.isComposing ||
    !e.ctrlKey ||
    !e.altKey ||
    e.metaKey ||
    e.shiftKey ||
    e.getModifierState?.('AltGraph')
  )
    return null;
  const target = e.target;
  if (target?.closest?.('input, textarea, select, [contenteditable=true], [contenteditable=""]'))
    return null;
  return routes[e.code]
    ? { kind: 'route', value: routes[e.code] }
    : e.code === 'Comma'
      ? { kind: 'preferences' }
      : e.code === 'KeyF'
        ? { kind: 'find' }
        : null;
}
export const shortcutHelp = () =>
  '<details class="section-gap"><summary>Keyboard shortcuts</summary><p>Tab moves between controls, Enter activates, and Escape closes a dialog. These optional shortcuts work outside text fields when the browser and operating system allow them.</p><dl class="file-meta shortcuts"><dt>Transfer desk</dt><dd>Ctrl + Alt + 1</dd><dt>Folder links</dt><dd>Ctrl + Alt + 2</dd><dt>Activity</dt><dd>Ctrl + Alt + 3</dd><dt>Preferences</dt><dd>Ctrl + Alt + ,</dd><dt>Find in activity</dt><dd>Ctrl + Alt + F</dd></dl></details>';

import { isClosed } from './ui.mjs';

// Quiet receipts still poll; an unfamiliar nonterminal status is always fast.
const quiet = new Set(['pending', 'waiting', 'paused']);
export const needsFastTransferPoll = (status) => !isClosed(status) && !quiet.has(status);

export function statePollDelay({
  hidden,
  connected,
  staging = false,
  pairing = false,
  modalOpen = false,
  transfers = [],
}) {
  if (hidden) return 10000;
  if (!connected) return 3500;
  return staging || pairing || modalOpen || transfers.some((t) => needsFastTransferPoll(t?.status))
    ? 1250
    : 2300;
}

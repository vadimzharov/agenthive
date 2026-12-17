export function advanceRestoreWait(state, responseOk) {
  const seenDown = state.seenDown || !responseOk;
  return {
    seenDown,
    ready: seenDown && responseOk,
  };
}

export const RESTORE_WAIT_TIMEOUT_MS = 180_000;

// How Muse's machine state (`vm_state` of GET /api/session) is read. One rule for both paths — the direct channel
// (GatewayClient) and the page path's session check (MuseDriver) — because the two readings drifted: the channel had
// learned that Muse answers UNKNOWN for machines that work at once, while the page check kept waiting for RUNNING,
// failed every session check and paused healthy accounts (Thử A and Thử B, 06/12).

/** A missing state is treated as running (older responses); this is what a wake waits for. */
export function vmRunning(state: unknown): boolean {
  return typeof state !== "string" || state === "" || /^(running|live|ready)$/i.test(state);
}

/**
 * Whether the machine is used as it is, before any wake: running states, a missing state and UNKNOWN. Muse reported
 * `UNKNOWN` for an account whose machine took the socket at once while a wake-first wait never saw RUNNING and failed
 * after 90 s (Thử B, 17/11; Thử A, 04/12); a socket that then fails still gets one wake + retry via `connect()`.
 */
export function vmConnectFirst(state: unknown): boolean {
  return vmRunning(state) || (typeof state === "string" && state.toUpperCase() === "UNKNOWN");
}

/** Muse disconnected the account itself ("Muse is disconnected — submit a ticket"): waking never brings it back. */
export function vmDisabled(state: unknown): boolean {
  return typeof state === "string" && state.toUpperCase() === "DISABLED";
}

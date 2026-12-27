import type { Me } from "./types";

// How long before a session ends to sign in again. Long enough that the round
// trip completes with room to spare, short enough that it is rare.
export const REAUTH_LEAD_MS = 60_000;

/**
 * When to sign in again, in ms: NaN when nothing says when the session ends.
 * The app sends people to the sign-in screen from this moment on, and the
 * screen keeps them from this moment on, so the two never send someone back
 * and forth.
 */
export function reauthAt(me: Me | undefined): number {
  return me?.session_expires_at ? new Date(me.session_expires_at).getTime() - REAUTH_LEAD_MS : NaN;
}

/**
 * Identifies this device in its playback requests (?player=), kept from one visit to the next: the server tells a seek
 * or a next episode here from a second device of the same account, even after a change of network.
 */
const KEY = "kinoria.player";

function read(): string {
  const fresh = Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) => b.toString(16).padStart(2, "0")).join("");
  try {
    const kept = localStorage.getItem(KEY);
    if (kept) return kept;
    localStorage.setItem(KEY, fresh);
  } catch {
    /* storage unavailable: the identifier holds for this visit */
  }
  return fresh;
}

export const playerParam = `player=${read()}`;

// Rules of the movie and episode player that need no browser (tested in test/playerrules.test.ts). No import here:
// node runs this file as is.

/** Position kept inside the film; total 0: duration unknown, only the start is a limit. */
export function clampPosition(at: number, total: number): number {
  return Math.max(0, total ? Math.min(at, total - 1) : at);
}

/** The stream ended well before the expected duration: it was cut, the film is not over. */
export function endedEarly(current: number, total: number): boolean {
  return total > 0 && current < total - 90;
}

/**
 * What became of the sound: announced by the HLS session (Safari, iOS), otherwise deduced from the selected track (the
 * server converts multichannel audio to AAC 5.1 for other browsers).
 */
export function soundOutput(announced: string | undefined, channels: string | undefined): string {
  return announced ?? (channels && !/^(mono|stereo|[12] channels?)$/.test(channels) ? "aac51" : "aac");
}

/** Query of the stream's address. Position, track and subtitles only count for a conversion (converted). */
export function streamQuery(q: {
  player: string;
  version: string;
  converted: boolean;
  offset: number;
  seekToken: string;
  audio: number;
  sid: string;
}): string {
  return [
    q.player,
    q.version,
    q.converted && q.offset > 0 ? `start=${q.offset.toFixed(1)}` : "",
    q.seekToken ? `seek=${q.seekToken}` : "",
    q.converted && q.audio > 0 ? `audio=${q.audio}` : "",
    q.converted && q.sid ? `sid=${q.sid}` : "",
  ]
    .filter(Boolean)
    .join("&");
}

export type KeyAction = "toggle" | "forward" | "back" | "fullscreen" | "mute" | "escape" | "show";

/**
 * What a key does in the player; undefined: not a key of the player. onControl: a button is selected (remote), arrows
 * and OK belong to it and only show the controls.
 */
export function keyAction(key: string, onControl: boolean): KeyAction | undefined {
  switch (key) {
    case " ":
    case "Enter":
      return onControl ? "show" : "toggle";
    case "k":
      return "toggle";
    case "ArrowRight":
      return onControl ? "show" : "forward";
    case "ArrowLeft":
      return onControl ? "show" : "back";
    case "ArrowUp":
    case "ArrowDown":
      return "show";
    case "l":
      return "forward";
    case "j":
      return "back";
    case "f":
      return "fullscreen";
    case "m":
      return "mute";
    case "Escape":
      return "escape";
  }
}

/** Keys of the progress bar: arrows ±10 s, Page Up / Page Down ±1 min (by), Home / End (to); undefined: none of them. */
export function sliderMove(key: string, total: number): { by: number } | { to: number } | undefined {
  switch (key) {
    case "ArrowLeft":
    case "ArrowDown":
      return { by: -10 };
    case "ArrowRight":
    case "ArrowUp":
      return { by: 10 };
    case "PageDown":
      return { by: -60 };
    case "PageUp":
      return { by: 60 };
    case "Home":
      return { to: 0 };
    case "End":
      return total ? { to: total - 1 } : undefined;
  }
}

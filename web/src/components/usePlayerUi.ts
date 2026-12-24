import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent, type RefObject } from "react";

/** Controls shown or hidden, and the audio and subtitles menu: its focus, and the remote's Back key that closes it. */
export function usePlayerUi(video: RefObject<HTMLVideoElement | null>) {
  const [ui, setUi] = useState(true);
  const hideTimer = useRef<number>(undefined);
  const [menu, setMenu] = useState(false);
  const menuOpen = useRef(false);
  menuOpen.current = menu;

  const poke = useCallback(() => {
    setUi(true);
    clearTimeout(hideTimer.current);
    // Controls stay visible while the audio menu is open.
    hideTimer.current = window.setTimeout(
      () => {
        if (video.current?.paused || menuOpen.current) return;
        setUi(false);
        // Controls hidden: no button selected any more, arrows go back to seeking forward and back.
        if ((document.activeElement as HTMLElement | null)?.closest(".player-controls")) (document.activeElement as HTMLElement).blur();
      },
      4000, // mockup: the controls hide after 4 s of playback
    );
  }, []);

  useEffect(() => () => clearTimeout(hideTimer.current), []);

  // Menu open: focus on the active item; closed while we were in it (remote): back to its button.
  const menuWasOpen = useRef(false);
  useEffect(() => {
    if (menu) {
      const el =
        document.querySelector<HTMLElement>(".player-panel .player-panel-item.active") ??
        document.querySelector<HTMLElement>(".player-panel .player-panel-item");
      el?.focus();
    } else if (menuWasOpen.current && (!document.activeElement || document.activeElement === document.body)) {
      document.querySelector<HTMLElement>(".player-chip[aria-expanded]")?.focus();
    }
    menuWasOpen.current = menu;
  }, [menu]);

  useEffect(() => {
    const back = (e: Event) => {
      if (!menuOpen.current) return;
      e.preventDefault();
      setMenu(false);
    };
    window.addEventListener("kinoria-back", back);
    return () => window.removeEventListener("kinoria-back", back);
  }, []);

  return { ui, setUi, poke, menu, setMenu, menuOpen };
}

/** Click or tap on the picture. */
export function useVideoTap({ video, ui, setUi, poke, toggle, step }: {
  video: RefObject<HTMLVideoElement | null>;
  ui: boolean;
  setUi: (shown: boolean) => void;
  poke: () => void;
  toggle: () => void;
  step: (delta: number) => void;
}) {
  // Touch screens (mockup, « Lecteur Kinoria »): a tap shows or hides the controls instead of pausing, a double tap on
  // either side moves 10 s back or forward, like the native players.
  const coarse = useMemo(() => typeof matchMedia === "function" && matchMedia("(pointer: coarse)").matches, []);
  const tapTimer = useRef<number | undefined>(undefined);
  const onVideoTap = (e: MouseEvent<HTMLVideoElement>) => {
    if (!coarse) {
      toggle();
      return;
    }
    e.stopPropagation(); // the player's own click shows the controls
    const x = e.clientX / window.innerWidth;
    if (tapTimer.current !== undefined) {
      window.clearTimeout(tapTimer.current);
      tapTimer.current = undefined;
      if (x < 0.4) step(-10);
      else if (x > 0.6) step(10);
      poke();
      return;
    }
    tapTimer.current = window.setTimeout(() => {
      tapTimer.current = undefined;
      if (ui && !video.current?.paused) setUi(false);
      else poke();
    }, 280);
  };
  useEffect(() => () => window.clearTimeout(tapTimer.current), []);

  return { coarse, onVideoTap };
}

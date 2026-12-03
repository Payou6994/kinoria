import { useEffect, useRef } from "react";

/**
 * Closes a menu, panel or dialog with the remote's Back key (Kinoria TV: "kinoria-back" event, Backspace in TV mode)
 * and with Escape, while it is open (ticket #159: Back used to leave the page behind an open menu).
 */
export function useBackClose(open: boolean, close: () => void) {
  const latest = useRef(close);
  latest.current = close;
  useEffect(() => {
    if (!open) return;
    const back = (e: Event) => {
      e.preventDefault();
      latest.current();
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape") latest.current();
    };
    window.addEventListener("kinoria-back", back);
    document.addEventListener("keydown", esc);
    return () => {
      window.removeEventListener("kinoria-back", back);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);
}

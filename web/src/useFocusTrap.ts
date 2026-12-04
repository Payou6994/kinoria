import { useEffect, type RefObject } from "react";

const FOCUSABLE = "a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex='-1'])";

/**
 * Keeps the keyboard inside an open dialog (ticket #160): focus moves to its first control, Tab and Shift+Tab cycle
 * within it, and the focus returns to where it was when the dialog closes.
 */
export function useFocusTrap(ref: RefObject<HTMLElement | null>, open = true) {
  useEffect(() => {
    const box = ref.current;
    if (!open || !box) return;
    const before = document.activeElement as HTMLElement | null;
    const controls = () => Array.from(box.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((el) => el.offsetParent !== null);
    if (!box.contains(document.activeElement)) controls()[0]?.focus();
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Tab") return;
      const list = controls();
      if (list.length === 0) return;
      const first = list[0];
      const last = list[list.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    box.addEventListener("keydown", key);
    return () => {
      box.removeEventListener("keydown", key);
      if (before && document.contains(before)) before.focus({ preventScroll: true });
    };
  }, [ref, open]);
}

// Keyboard or remote navigation: arrows between tiles and rows, Enter to open, Back to go back.
// A row carries data-nav-row, its focusable elements data-nav-item.

import { tvApp } from "./device";
import { findAgain, placeOf, type Item, type Place } from "./focusmemory";
import { scrollBy } from "./navscroll";
import { erasesText } from "./textfield";

/**
 * Scrolling: instant on the TV. An animated scroll on every key press (key held: about ten per second)
 * piles up and makes the TV browser lag.
 */
const SCROLL: ScrollBehavior = tvApp ? "auto" : "smooth";

const ROW = "[data-nav-row]";
const ITEM = "[data-nav-item]";

function items(row: Element): HTMLElement[] {
  return Array.from(row.querySelectorAll<HTMLElement>(ITEM)).filter(
    (el) => !(el as HTMLButtonElement).disabled && el.offsetParent !== null && el.getBoundingClientRect().width > 0,
  );
}

/** A row laid out as a CSS grid whose every item is a visible tile (no measuring needed, see gridOf). */
const GRID = "data-nav-grid";

/** Tiles of a grid row and its number of columns, read from grid-template-columns (one value per column). */
function gridOf(row: Element): { list: HTMLElement[]; cols: number } | undefined {
  const list = Array.from(row.querySelectorAll<HTMLElement>(ITEM));
  if (list.length === 0) return undefined;
  const cols = getComputedStyle(row).gridTemplateColumns.split(" ").filter(Boolean).length;
  return { list, cols: Math.max(1, cols) };
}

/**
 * Rows of the page, without measuring them: only the ones needed are measured afterwards (the programme guide has
 * ~1,000 of them, measuring them all on every key press forced a full layout).
 */
function rows(): Element[] {
  return Array.from(document.querySelectorAll(ROW));
}

/** Next usable row (with a selectable element) from index i, in direction step. */
function nextRow(all: Element[], i: number, step: number): Element | undefined {
  for (; i >= 0 && i < all.length; i += step) {
    const usable = all[i].hasAttribute(GRID) ? all[i].querySelector(ITEM) !== null : items(all[i]).length > 0;
    if (usable) return all[i];
  }
  return undefined;
}

function centerX(el: Element) {
  const r = el.getBoundingClientRect();
  return r.left + r.width / 2;
}

/**
 * Banner stuck at the top of the page (programme guide): its bottom once stuck, for an element after it, which must stay
 * below. Not where the banner is now: before the first scroll it is still under the screen, and the page did not move.
 */
function coveredBy(el: HTMLElement): number {
  const banner = document.querySelector<HTMLElement>("[data-nav-sticky]");
  if (!banner || !(banner.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING)) return 0;
  return (parseFloat(getComputedStyle(banner).top) || 0) + banner.offsetHeight;
}

function focus(el: HTMLElement, row: Element) {
  el.focus({ preventScroll: true });
  if (row.closest("header")) {
    window.scrollTo({ top: 0, behavior: SCROLL });
    return;
  }
  const by = scrollBy(el.getBoundingClientRect(), window.innerHeight, coveredBy(el));
  if (by !== undefined) window.scrollTo({ top: window.scrollY + by, behavior: SCROLL });
}

const FOCUSABLE = "a[href], button, input, select, textarea, [tabindex]:not([tabindex='-1'])";

/**
 * Fallback for pages without marked rows (sign-in, profiles, administration, dialogs): go to the nearest
 * focusable element in the arrow's direction.
 */
function spatial(key: string) {
  const els = Array.from(document.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (el) => !(el as HTMLButtonElement).disabled && el.offsetParent !== null && el.getAttribute("aria-hidden") !== "true",
  );
  if (els.length === 0) return;
  const active = document.activeElement as HTMLElement | null;
  if (!active || active === document.body || !els.includes(active)) {
    els[0].focus();
    els[0].scrollIntoView({ block: "nearest" });
    return;
  }
  const a = active.getBoundingClientRect();
  const ax = a.left + a.width / 2;
  const ay = a.top + a.height / 2;
  let best: HTMLElement | null = null;
  let bestScore = Infinity;
  for (const el of els) {
    if (el === active) continue;
    const r = el.getBoundingClientRect();
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    const dx = x - ax;
    const dy = y - ay;
    // Only in the right direction; the lateral offset counts double.
    let main: number, side: number;
    switch (key) {
      case "ArrowRight":
        main = dx; side = dy; break;
      case "ArrowLeft":
        main = -dx; side = dy; break;
      case "ArrowDown":
        main = dy; side = dx; break;
      default:
        main = -dy; side = dx;
    }
    if (main <= 1) continue;
    const score = main + 2 * Math.abs(side);
    if (score < bestScore) {
      bestScore = score;
      best = el;
    }
  }
  if (best) {
    best.focus();
    best.scrollIntoView({ block: "nearest" });
  }
}

function move(key: string) {
  const all = rows();
  // No usable row (player, controls hidden): ←/→ stay with the player. nextRow stops at the first one.
  if (!nextRow(all, 0, 1)) {
    // Player: without a row (controls hidden), ←/→ stay with the player.
    if (!document.querySelector("[data-nav-seek]")) spatial(key);
    return;
  }
  const active = document.activeElement as HTMLElement | null;
  const row = active?.closest(ROW);
  const ri = row ? all.indexOf(row) : -1;

  if (ri < 0 || !active?.matches(ITEM)) {
    // Player: with no button selected, ←/→ seek forward or back (handled by the player).
    if ((key === "ArrowLeft" || key === "ArrowRight") && document.querySelector("[data-nav-seek]")) return;
    // Selected element outside the rows (lone button, confirmation dialog): search by geometry.
    if (active && active !== document.body && active.matches(FOCUSABLE)) {
      spatial(key);
      return;
    }
    const body = all.filter((r) => !r.closest("header"));
    const first = nextRow(body, 0, 1) ?? nextRow(all, 0, 1);
    if (!first) return;
    const it = items(first)[0];
    if (it) focus(it, first);
    return;
  }

  // CSS grid marked data-nav-grid (channels, Browse): moves by index, columns read from the grid itself. Measuring every
  // tile on each key press (1,000 channels) took 16 ms on a PC and far more on the TV.
  const grid = row!.hasAttribute(GRID) ? gridOf(row!) : undefined;
  if (grid) {
    const i = grid.list.indexOf(active);
    const step = key === "ArrowRight" ? 1 : key === "ArrowLeft" ? -1 : key === "ArrowDown" ? grid.cols : -grid.cols;
    const lastLine = Math.floor((grid.list.length - 1) / grid.cols);
    let j = i + step;
    // Down onto the last, shorter line: its last tile.
    if (key === "ArrowDown" && j >= grid.list.length && Math.floor(i / grid.cols) < lastLine) j = grid.list.length - 1;
    if (j >= 0 && j < grid.list.length) {
      focus(grid.list[j], row!);
      return;
    }
    if (key === "ArrowLeft" || key === "ArrowRight") return;
  } else if (key === "ArrowLeft" || key === "ArrowRight") {
    const list = items(row!);
    const i = list.indexOf(active) + (key === "ArrowRight" ? 1 : -1);
    if (i >= 0 && i < list.length) focus(list[i], row!);
    return;
  }

  const x = centerX(active);
  const down = key === "ArrowDown";

  // Multi-line row without data-nav-grid: first move to another line within the same row.
  const cur = active.getBoundingClientRect();
  const sameRow = grid
    ? []
    : items(row!).filter((el) => {
        const r = el.getBoundingClientRect();
        return down ? r.top > cur.bottom - 4 : r.bottom < cur.top + 4;
      });
  if (sameRow.length) {
    const lineTop = (el: HTMLElement) => el.getBoundingClientRect().top;
    const nearest = sameRow.reduce((a, b) => (down ? (lineTop(b) < lineTop(a) ? b : a) : lineTop(b) > lineTop(a) ? b : a));
    const line = sameRow.filter((el) => Math.abs(lineTop(el) - lineTop(nearest)) < 4);
    focus(line.reduce((a, b) => (Math.abs(centerX(b) - x) < Math.abs(centerX(a) - x) ? b : a)), row!);
    return;
  }

  const target = nextRow(all, ri + (down ? 1 : -1), down ? 1 : -1);
  if (!target) {
    spatial(key); // no more rows in this direction: lone button below or above
    return;
  }
  // Entering a grid: only its first line (going down) or its last one (going up) are candidates.
  const tg = target.hasAttribute(GRID) ? gridOf(target) : undefined;
  const candidates = tg
    ? down
      ? tg.list.slice(0, tg.cols)
      : tg.list.slice(Math.floor((tg.list.length - 1) / tg.cols) * tg.cols)
    : items(target);
  const onScreen = candidates.filter((el) => {
    const r = el.getBoundingClientRect();
    return r.right > 0 && r.left < window.innerWidth;
  });
  const pool = onScreen.length ? onScreen : candidates;
  const best = pool.reduce((a, b) => (Math.abs(centerX(b) - x) < Math.abs(centerX(a) - x) ? b : a));
  focus(best, target);
}

/**
 * Focus memory per page: coming back to a page (Back, end of a player) selects again the element that was selected
 * there (focusmemory.ts); the remote no longer starts from nothing. A page still loading is waited for (RESTORE_FOR).
 */
const lastFocus = new Map<string, Place>();
const RESTORE_FOR = 4000;

/** Items of the page, as the focus memory knows them: data-nav-id of their row, data-nav-key of their tile. */
const known = (els: ArrayLike<Element>): Item[] =>
  Array.from(els, (el) => {
    const key = el.getAttribute("data-nav-key") ?? undefined;
    return { key, row: key === undefined ? undefined : (el.closest("[data-nav-id]")?.getAttribute("data-nav-id") ?? undefined) };
  });
const pageKey = () => location.pathname + location.search;

function rememberFocus(e: FocusEvent) {
  const el = e.target as HTMLElement | null;
  if (!el?.matches?.(ITEM)) return;
  const all = document.querySelectorAll(ITEM);
  const i = Array.prototype.indexOf.call(all, el);
  if (i < 0) return;
  // Without a title (channel tiles, by the thousand): its rank is all there is to know, at each key press.
  lastFocus.set(pageKey(), el.hasAttribute("data-nav-key") ? placeOf(known(all), i) : { rank: i, inRow: 0 });
}

function restoreFocus() {
  const key = pageKey();
  const place = lastFocus.get(key);
  if (!place) return;
  const until = performance.now() + RESTORE_FOR;
  const attempt = () => {
    if (pageKey() !== key) return; // left again meanwhile
    const active = document.activeElement;
    if (active && active !== document.body) return; // the page chose its own focus
    const late = performance.now() >= until;
    const all = document.querySelectorAll<HTMLElement>(ITEM);
    const el = all[findAgain(known(all), place, late)];
    if (el) {
      el.focus({ preventScroll: true });
      el.scrollIntoView({ block: "nearest", inline: "nearest" });
    } else if (!late) window.setTimeout(attempt, 100);
  };
  window.setTimeout(attempt, 50);
}

export function installKeyboardNav(onBack: () => void) {
  const handler = (e: KeyboardEvent) => {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    const t = e.target as HTMLElement;
    // Drop-down lists stay in the navigation (OK opens them). In a single-line field, ←/→ move the
    // cursor and ↑/↓ go to the neighbouring field; text areas keep all their arrows.
    if (t.matches("textarea, [contenteditable]")) return;
    if (t.matches("input") && (e.key === "ArrowLeft" || e.key === "ArrowRight")) return;
    if (e.key === "Backspace" && erasesText(t as HTMLInputElement)) return;
    switch (e.key) {
      case "ArrowLeft":
      case "ArrowRight":
      case "ArrowUp":
      case "ArrowDown":
        e.preventDefault();
        move(e.key);
        break;
      case "Backspace":
      case "BrowserBack":
      case "GoBack":
        e.preventDefault();
        // An open menu or dialog closes first (useBackClose), as with the Kinoria TV Back key.
        if (window.dispatchEvent(new Event("kinoria-back", { cancelable: true }))) onBack();
        break;
    }
  };
  window.addEventListener("keydown", handler);
  document.addEventListener("focusin", rememberFocus);
  window.addEventListener("popstate", restoreFocus);
  // Back key of the Kinoria TV application: the page can keep it for itself (close a menu) by cancelling
  // the "kinoria-back" event; otherwise the application goes back to the previous page.
  (window as unknown as { kinoriaBack?: () => boolean }).kinoriaBack = () => !window.dispatchEvent(new Event("kinoria-back", { cancelable: true }));
  return () => {
    window.removeEventListener("keydown", handler);
    document.removeEventListener("focusin", rememberFocus);
    window.removeEventListener("popstate", restoreFocus);
  };
}

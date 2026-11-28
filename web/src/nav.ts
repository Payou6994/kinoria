// Navigation au clavier ou à la télécommande : flèches entre vignettes et rangées, Entrée pour ouvrir, Retour pour revenir.
// Une rangée porte data-nav-row, ses éléments focusables data-nav-item.

import { tvApp } from "./device";

/**
 * Défilement : immédiat sur la TV. Un défilement animé à chaque appui (touche maintenue : une dizaine par seconde)
 * s'empile et fait ramer le navigateur de la télévision.
 */
const SCROLL: ScrollBehavior = tvApp ? "auto" : "smooth";

const ROW = "[data-nav-row]";
const ITEM = "[data-nav-item]";

function items(row: Element): HTMLElement[] {
  return Array.from(row.querySelectorAll<HTMLElement>(ITEM)).filter(
    (el) => !(el as HTMLButtonElement).disabled && el.offsetParent !== null && el.getBoundingClientRect().width > 0,
  );
}

/**
 * Rangées de la page, sans les mesurer : seules celles dont on a besoin le sont ensuite (le guide des programmes en a
 * ~1 000, les mesurer toutes à chaque touche forçait une mise en page complète).
 */
function rows(): Element[] {
  return Array.from(document.querySelectorAll(ROW));
}

/** Prochaine rangée utilisable (avec un élément sélectionnable) à partir de l'indice i, dans le sens step. */
function nextRow(all: Element[], i: number, step: number): Element | undefined {
  for (; i >= 0 && i < all.length; i += step) {
    if (items(all[i]).length > 0) return all[i];
  }
  return undefined;
}

function centerX(el: Element) {
  const r = el.getBoundingClientRect();
  return r.left + r.width / 2;
}

function focus(el: HTMLElement, row: Element) {
  el.focus({ preventScroll: true });
  if (row.closest("header")) {
    window.scrollTo({ top: 0, behavior: SCROLL });
    return;
  }
  const r = el.getBoundingClientRect();
  // Bandeau collé en haut de la page (guide des programmes) : l'élément sélectionné doit rester en dessous.
  const sticky = document.querySelector("[data-nav-sticky]")?.getBoundingClientRect().bottom ?? 0;
  const top = Math.max(80, sticky);
  // Marge en bas : la vignette sélectionnée (agrandie) ne doit pas toucher le bord de l'écran.
  if (r.top < top || r.bottom > window.innerHeight - 40) {
    const at = sticky > 0 ? sticky + 12 : window.innerHeight * 0.25;
    window.scrollTo({ top: window.scrollY + r.top - at, behavior: SCROLL });
  }
}

const FOCUSABLE = "a[href], button, input, select, textarea, [tabindex]:not([tabindex='-1'])";

/**
 * Repli pour les pages sans rangées marquées (connexion, profils, administration, fenêtres) : on va vers l'élément
 * focusable le plus proche dans la direction de la flèche.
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
    // Dans la bonne direction seulement ; l'écart latéral compte double.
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
  // Aucune rangée utilisable (lecteur, commandes masquées) : ←/→ restent au lecteur. nextRow s'arrête à la première.
  if (!nextRow(all, 0, 1)) {
    // Lecteur : sans rangée (commandes masquées), ←/→ restent au lecteur.
    if (!document.querySelector("[data-nav-seek]")) spatial(key);
    return;
  }
  const active = document.activeElement as HTMLElement | null;
  const row = active?.closest(ROW);
  const ri = row ? all.indexOf(row) : -1;

  if (ri < 0 || !active?.matches(ITEM)) {
    // Lecteur : sans bouton sélectionné, ←/→ servent à avancer ou reculer (gérés par le lecteur).
    if ((key === "ArrowLeft" || key === "ArrowRight") && document.querySelector("[data-nav-seek]")) return;
    // Élément sélectionné hors des rangées (bouton isolé, fenêtre de confirmation) : recherche par la géométrie.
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

  if (key === "ArrowLeft" || key === "ArrowRight") {
    const list = items(row!);
    const i = list.indexOf(active) + (key === "ArrowRight" ? 1 : -1);
    if (i >= 0 && i < list.length) focus(list[i], row!);
    return;
  }

  const x = centerX(active);
  const down = key === "ArrowDown";

  // Grille sur plusieurs lignes : on change d'abord de ligne dans la même rangée.
  const cur = active.getBoundingClientRect();
  const sameRow = items(row!).filter((el) => {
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
    spatial(key); // plus de rangée dans cette direction : bouton isolé en dessous ou au-dessus
    return;
  }
  const candidates = items(target);
  const onScreen = candidates.filter((el) => {
    const r = el.getBoundingClientRect();
    return r.right > 0 && r.left < window.innerWidth;
  });
  const pool = onScreen.length ? onScreen : candidates;
  const best = pool.reduce((a, b) => (Math.abs(centerX(b) - x) < Math.abs(centerX(a) - x) ? b : a));
  focus(best, target);
}

export function installKeyboardNav(onBack: () => void) {
  const handler = (e: KeyboardEvent) => {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    const t = e.target as HTMLElement;
    // Les listes déroulantes restent dans la navigation (OK les ouvre). Dans un champ d'une ligne, ←/→ déplacent le
    // curseur et ↑/↓ passent au champ voisin ; les zones de texte gardent toutes leurs flèches.
    if (t.matches("textarea, [contenteditable]")) return;
    if (t.matches("input") && (e.key === "ArrowLeft" || e.key === "ArrowRight")) return;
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
        onBack();
        break;
    }
  };
  window.addEventListener("keydown", handler);
  // Touche Retour de l'application Kinoria TV : la page peut la garder pour elle (fermer un menu) en annulant
  // l'évènement « kinoria-back » ; sinon l'application revient à la page précédente.
  (window as unknown as { kinoriaBack?: () => boolean }).kinoriaBack = () => !window.dispatchEvent(new Event("kinoria-back", { cancelable: true }));
  return () => window.removeEventListener("keydown", handler);
}

// Where to scroll so that the element selected with the remote is on screen. No import: node tests this file as is.

/** Positions from the top of the screen, in pixels. */
export interface Selected {
  top: number;
  bottom: number;
}

/**
 * Distance to scroll by, undefined when the element is already well in view. covered: bottom of the banner stuck at the
 * top of the page (programme guide) when the element is under it, once stuck; 0 without one.
 */
export function scrollBy(el: Selected, screen: number, covered: number): number | undefined {
  // Bottom margin: the selected (enlarged) tile must not touch the edge of the screen.
  if (el.top >= Math.max(80, covered) && el.bottom <= screen - 40) return undefined;
  return el.top - (covered > 0 ? covered + 12 : screen * 0.25);
}

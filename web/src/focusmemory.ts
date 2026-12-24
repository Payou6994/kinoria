/**
 * Selection kept per page, found again when coming back to it (Back, end of a player). The rows of a page load one
 * after the other (« Reprendre » and the suggestions after the rest) and may have changed meanwhile (the film just
 * watched moves first, or leaves): an element is known by its row and its title, not by its rank in the page.
 */
export interface Place {
  /** Row and title of the element, when it has them (tiles). */
  row?: string;
  key?: string;
  /** Rank in its row, and in the page. */
  inRow: number;
  rank: number;
}

/** Element of the page: its row and its title, if any. */
export type Item = Pick<Place, "row" | "key">;

export function placeOf(items: Item[], rank: number): Place {
  const { row, key } = items[rank];
  return { row, key, rank, inRow: row === undefined ? 0 : items.slice(0, rank).filter((i) => i.row === row).length };
}

/**
 * Rank of the element to select again, -1 when it may still come. late: the page had time to load.
 */
export function findAgain(items: Item[], place: Place, late: boolean): number {
  if (place.row === undefined) return place.rank < items.length ? place.rank : -1;
  const same = items.findIndex((i) => i.row === place.row && i.key === place.key);
  if (same >= 0 || !late) return same;
  // Gone from its row: the tile that took its place, or the row's last one.
  const inRow = items.flatMap((i, rank) => (i.row === place.row ? [rank] : []));
  return inRow.length ? inRow[Math.min(place.inRow, inRow.length - 1)] : -1;
}

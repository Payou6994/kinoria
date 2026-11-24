import { useSyncExternalStore } from "react";

// Liste locale au navigateur, en attendant les profils côté serveur.
const KEY = "bingarr.mylist";
const listeners = new Set<() => void>();

function read(): number[] {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x) => typeof x === "number") : [];
  } catch {
    return [];
  }
}

let current = read();

function write(ids: number[]) {
  current = ids;
  try {
    localStorage.setItem(KEY, JSON.stringify(ids));
  } catch {
    /* stockage indisponible : la liste reste en mémoire */
  }
  listeners.forEach((l) => l());
}

export function useMyList() {
  const ids = useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
  return {
    ids,
    has: (id: number) => ids.includes(id),
    toggle: (id: number) => write(ids.includes(id) ? ids.filter((x) => x !== id) : [id, ...ids]),
  };
}

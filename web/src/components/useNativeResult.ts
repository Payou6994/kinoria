import { useEffect, useRef } from "react";
import type { nativePlayer, NativeResult } from "../device";

/** Hears the application's player when it closes (window.kinoriaPlayerDone); an unreadable answer is an empty one. */
export function useNativeResult<T extends NativeResult>(native: ReturnType<typeof nativePlayer>, onDone: (r: T) => void) {
  const done = useRef(onDone);
  done.current = onDone;
  useEffect(() => {
    if (!native) return;
    const w = window as unknown as { kinoriaPlayerDone?: (json: string) => void };
    w.kinoriaPlayerDone = (json: string) => {
      try {
        done.current(JSON.parse(json) as T);
      } catch {
        done.current({} as T);
      }
    };
    return () => {
      delete w.kinoriaPlayerDone;
    };
  }, [native]);
}

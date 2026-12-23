/**
 * Where to start again after an error of the apps' player: the position it reported (seconds), or the one it was
 * started at when it had not begun.
 */
export function retryPosition(startedAt: number, reported?: number): number {
  return reported !== undefined && reported > 0 ? reported : startedAt;
}

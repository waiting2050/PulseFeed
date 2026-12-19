// A quick vertical swipe on the video steps through already loaded clips.
export function swipeStep(dx, dy, elapsedMs) {
  if (elapsedMs > 550 || Math.abs(dy) < 65 || Math.abs(dy) < Math.abs(dx) * 1.6) return 0
  return dy < 0 ? 1 : -1
}

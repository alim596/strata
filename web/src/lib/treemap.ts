// Squarified treemap (Bruls, Huizing & van Wijk, 2000), hand-implemented.
//
// One deliberate deviation from the paper: items are laid in the caller's
// order rather than sorted by descending value. Strata animates the map
// through time, and layout stability between adjacent time steps matters
// more than optimal aspect ratios — callers pre-sort by path so a file
// stays in the same neighborhood as it grows.

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export type Layout<K extends string | number> = Map<K, Rect>;

// worstAspect implements the paper's fitness test: the worst aspect ratio
// among row areas R laid along a side of length `side`.
function worstAspect(areas: number[], side: number): number {
  let sum = 0;
  let max = 0;
  let min = Infinity;
  for (const a of areas) {
    sum += a;
    if (a > max) max = a;
    if (a < min) min = a;
  }
  const s2 = sum * sum;
  const w2 = side * side;
  return Math.max((w2 * max) / s2, s2 / (w2 * min));
}

// squarify lays items into rect, writing results into out. Items with
// value <= 0 get zero-area rects at the parent origin so they can tween
// in and out gracefully.
export function squarify<K extends string | number>(
  items: { key: K; value: number }[],
  rect: Rect,
  out: Layout<K>,
): void {
  for (const i of items) {
    if (i.value <= 0) out.set(i.key, { x: rect.x, y: rect.y, w: 0, h: 0 });
  }
  const positive = items.filter((i) => i.value > 0);
  const total = positive.reduce((s, i) => s + i.value, 0);
  if (total <= 0 || rect.w <= 1 || rect.h <= 1) return;

  const scale = (rect.w * rect.h) / total;
  let x = rect.x;
  let y = rect.y;
  let w = rect.w;
  let h = rect.h;
  let row: { key: K; area: number }[] = [];

  const flushRow = () => {
    if (row.length === 0) return;
    const rowArea = row.reduce((s, r) => s + r.area, 0);
    const vertical = w >= h; // row occupies a vertical strip of the shorter side
    const side = vertical ? h : w;
    const thickness = rowArea / side;
    let offset = 0;
    for (const r of row) {
      const len = r.area / thickness;
      out.set(
        r.key,
        vertical
          ? { x, y: y + offset, w: thickness, h: len }
          : { x: x + offset, y, w: len, h: thickness },
      );
      offset += len;
    }
    if (vertical) {
      x += thickness;
      w -= thickness;
    } else {
      y += thickness;
      h -= thickness;
    }
    row = [];
  };

  for (const item of positive) {
    const area = item.value * scale;
    const side = Math.min(w, h);
    if (row.length > 0) {
      const areas = row.map((r) => r.area);
      if (worstAspect([...areas, area], side) > worstAspect(areas, side)) {
        flushRow();
      }
    }
    row.push({ key: item.key, area });
  }
  flushRow();
}

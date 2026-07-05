// The scene turns a Model + a time index into treemap geometry and colors,
// and renders it to canvas with tweened transitions. All layout math lives
// here; Svelte components stay declarative.

import type { Model, ModelFile, Insights } from "./api";
import { squarify, type Rect } from "./treemap";

export type ColorMode = "age" | "heat" | "owner" | "lang";

// warm sediment ramp: young sand -> old umber
const SEDIMENT = ["#f0cd8a", "#dfb06a", "#c69354", "#a87844", "#875e37", "#67482c", "#4c3623"];
// heat ramp for recent churn
const HEAT = ["#3a3129", "#5c4632", "#8a5c33", "#bb7434", "#e88f35", "#ff9f40"];
const OWNER_PALETTE = ["#e0a458", "#7fb069", "#6494aa", "#b678b0", "#c98f8f", "#8a9b6e", "#d0a5c0", "#74a8a0", "#bb8b60", "#9584b5"];
const LANG_PALETTE = OWNER_PALETTE;

export interface Node {
  file: ModelFile;
  rect: Rect;        // current (tweened)
  target: Rect;      // layout target for the active time index
  color: string;
  alive: boolean;
  dir: string;
}

export interface DirBox {
  name: string;
  rect: Rect;
}

const GAP = 2;
const HEAT_WINDOW = 8; // trailing buckets that count as "recent"

export class Scene {
  model: Model;
  insights: Insights;
  nodes: Node[] = [];
  dirs: DirBox[] = [];
  private cum: Int32Array[] = []; // per file: cumulative churn per event index
  private width = 0;
  private height = 0;

  constructor(model: Model, insights: Insights) {
    this.model = model;
    this.insights = insights;
    for (const f of model.files) {
      const c = new Int32Array(f.events.length);
      let acc = 0;
      f.events.forEach((e, i) => {
        acc += Math.max(1, e[1] + e[2]);
        c[i] = acc;
      });
      this.cum.push(c);
      this.nodes.push({
        file: f,
        rect: { x: 0, y: 0, w: 0, h: 0 },
        target: { x: 0, y: 0, w: 0, h: 0 },
        color: "#000",
        alive: false,
        dir: topDir(f.path),
      });
    }
  }

  // massAt: a file's visual weight at bucket t — sqrt of cumulative churn,
  // zero before creation and after deletion.
  private massAt(fi: number, t: number): number {
    const f = this.model.files[fi];
    if (f.created > t || (f.deleted !== -1 && f.deleted <= t)) return 0;
    const ev = f.events;
    // binary search: last event with bucket <= t
    let lo = 0, hi = ev.length - 1, idx = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (ev[mid][0] <= t) {
        idx = mid;
        lo = mid + 1;
      } else hi = mid - 1;
    }
    if (idx < 0) return 0;
    return Math.sqrt(this.cum[fi][idx]);
  }

  private recentChurn(fi: number, t: number): number {
    const f = this.model.files[fi];
    let sum = 0;
    for (let i = f.events.length - 1; i >= 0; i--) {
      const [b, a, d] = f.events[i];
      if (b > t) continue;
      if (b < t - HEAT_WINDOW) break;
      sum += a + d;
    }
    return sum;
  }

  resize(width: number, height: number) {
    this.width = width;
    this.height = height;
  }

  // layout recomputes targets for time index t: two-level squarified
  // treemap (directories, then files inside each directory).
  layout(t: number, mode: ColorMode) {
    const byDir = new Map<string, { idx: number; mass: number }[]>();
    for (let i = 0; i < this.nodes.length; i++) {
      const mass = this.massAt(i, t);
      const dir = this.nodes[i].dir;
      if (!byDir.has(dir)) byDir.set(dir, []);
      byDir.get(dir)!.push({ idx: i, mass });
    }

    const dirItems = [...byDir.entries()]
      .map(([dir, files]) => ({
        key: dir,
        value: files.reduce((s, f) => s + f.mass, 0),
      }))
      .sort((a, b) => (a.key < b.key ? -1 : 1)); // stable order by name

    const dirLayout = new Map<string, Rect>();
    squarify(dirItems, { x: 0, y: 0, w: this.width, h: this.height }, dirLayout);

    this.dirs = [];
    for (const [dir, files] of byDir) {
      const dr = dirLayout.get(dir);
      if (!dr || dr.w < GAP * 2 || dr.h < GAP * 2) {
        for (const f of files) this.setDead(f.idx, dr);
        continue;
      }
      if (dr.w > 46 && dr.h > 26) this.dirs.push({ name: dir, rect: dr });
      const inner: Rect = {
        x: dr.x + GAP, y: dr.y + GAP, w: dr.w - GAP * 2, h: dr.h - GAP * 2,
      };
      const items = files
        .map((f) => ({ key: f.idx, value: f.mass }))
        .sort((a, b) => {
          const pa = this.model.files[a.key].path;
          const pb = this.model.files[b.key].path;
          return pa < pb ? -1 : 1;
        });
      const fl = new Map<number, Rect>();
      squarify(items, inner, fl);
      for (const f of files) {
        const n = this.nodes[f.idx];
        const r = fl.get(f.idx)!;
        n.alive = f.mass > 0;
        n.target = r;
        n.color = this.colorFor(f.idx, t, mode);
      }
    }
  }

  private setDead(idx: number, parent?: Rect) {
    const n = this.nodes[idx];
    n.alive = false;
    n.target = { x: parent?.x ?? 0, y: parent?.y ?? 0, w: 0, h: 0 };
  }

  private colorFor(fi: number, t: number, mode: ColorMode): string {
    const f = this.model.files[fi];
    switch (mode) {
      case "age": {
        const age = (t - f.created) / Math.max(1, this.model.buckets.length - 1);
        return SEDIMENT[Math.min(SEDIMENT.length - 1, Math.floor(age * SEDIMENT.length * 1.6))];
      }
      case "heat": {
        const churn = this.recentChurn(fi, t);
        if (churn === 0) return HEAT[0];
        const level = Math.min(HEAT.length - 1, 1 + Math.floor(Math.log2(1 + churn) / 2));
        return HEAT[level];
      }
      case "owner": {
        const a = f.authors[0]?.a ?? 0;
        return OWNER_PALETTE[a % OWNER_PALETTE.length];
      }
      case "lang": {
        let h = 0;
        for (const ch of f.ext) h = (h * 31 + ch.charCodeAt(0)) | 0;
        return LANG_PALETTE[Math.abs(h) % LANG_PALETTE.length];
      }
    }
  }

  // tween advances current rects toward targets; returns true while moving.
  tween(): boolean {
    let moving = false;
    for (const n of this.nodes) {
      const r = n.rect, tr = n.target;
      const k = 0.18;
      const dx = tr.x - r.x, dy = tr.y - r.y, dw = tr.w - r.w, dh = tr.h - r.h;
      if (Math.abs(dx) + Math.abs(dy) + Math.abs(dw) + Math.abs(dh) > 0.75) {
        moving = true;
        r.x += dx * k;
        r.y += dy * k;
        r.w += dw * k;
        r.h += dh * k;
      } else {
        n.rect = { ...tr };
      }
    }
    return moving;
  }

  render(ctx: CanvasRenderingContext2D, selected: number | null, coupledWith: Set<number>) {
    ctx.clearRect(0, 0, this.width, this.height);
    for (const n of this.nodes) {
      if (n.rect.w < 0.6 || n.rect.h < 0.6) continue;
      ctx.fillStyle = n.color;
      ctx.fillRect(n.rect.x + 0.5, n.rect.y + 0.5, Math.max(0.5, n.rect.w - 1), Math.max(0.5, n.rect.h - 1));
      if (coupledWith.has(n.file.id)) {
        ctx.strokeStyle = "#ffd9a0";
        ctx.lineWidth = 1.5;
        ctx.strokeRect(n.rect.x + 1, n.rect.y + 1, n.rect.w - 2, n.rect.h - 2);
      }
      if (selected === n.file.id) {
        ctx.strokeStyle = "#ffffff";
        ctx.lineWidth = 2;
        ctx.strokeRect(n.rect.x + 1, n.rect.y + 1, n.rect.w - 2, n.rect.h - 2);
      }
    }
    // directory labels
    ctx.font = "600 11px 'IBM Plex Mono', monospace";
    ctx.textBaseline = "top";
    for (const d of this.dirs) {
      if (d.rect.w < 46 || d.rect.h < 26) continue;
      ctx.fillStyle = "rgba(20, 16, 12, 0.55)";
      const label = d.name;
      const tw = ctx.measureText(label).width;
      if (tw < d.rect.w - 8) {
        ctx.fillRect(d.rect.x + 2, d.rect.y + 2, tw + 8, 15);
        ctx.fillStyle = "#f4e9d4";
        ctx.fillText(label, d.rect.x + 6, d.rect.y + 4);
      }
    }
    // coupling lines from the selected node
    if (selected !== null && coupledWith.size > 0) {
      const sel = this.nodes.find((n) => n.file.id === selected);
      if (sel && sel.rect.w > 0) {
        const sx = sel.rect.x + sel.rect.w / 2;
        const sy = sel.rect.y + sel.rect.h / 2;
        ctx.strokeStyle = "rgba(255, 217, 160, 0.65)";
        ctx.lineWidth = 1.2;
        for (const n of this.nodes) {
          if (!coupledWith.has(n.file.id) || n.rect.w <= 0) continue;
          const tx = n.rect.x + n.rect.w / 2;
          const ty = n.rect.y + n.rect.h / 2;
          ctx.beginPath();
          ctx.moveTo(sx, sy);
          ctx.quadraticCurveTo((sx + tx) / 2, Math.min(sy, ty) - 40, tx, ty);
          ctx.stroke();
        }
      }
    }
  }

  hit(x: number, y: number): Node | null {
    // smallest alive rect containing the point wins
    let best: Node | null = null;
    let bestArea = Infinity;
    for (const n of this.nodes) {
      const r = n.rect;
      if (!n.alive || r.w <= 0) continue;
      if (x >= r.x && x <= r.x + r.w && y >= r.y && y <= r.y + r.h) {
        const area = r.w * r.h;
        if (area < bestArea) {
          best = n;
          bestArea = area;
        }
      }
    }
    return best;
  }
}

export function topDir(path: string): string {
  const i = path.indexOf("/");
  return i === -1 ? "·root" : path.slice(0, i);
}

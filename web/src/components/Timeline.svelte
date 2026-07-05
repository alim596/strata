<script lang="ts">
  import type { Model } from "../lib/api";

  let {
    model,
    timeIdx = $bindable(),
    playing,
    ontoggle,
  }: {
    model: Model | null;
    timeIdx: number;
    playing: boolean;
    ontoggle: () => void;
  } = $props();

  let wrap: HTMLDivElement;
  let canvas: HTMLCanvasElement;
  let dragging = false;

  const dateOf = $derived.by(() => {
    if (!model || model.buckets.length === 0) return "";
    const d = new Date(model.buckets[Math.min(timeIdx, model.buckets.length - 1)] * 1000);
    return d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
  });

  // activity area chart + scrub cursor
  $effect(() => {
    if (!model || !canvas) return;
    void timeIdx;
    const ctx = canvas.getContext("2d")!;
    const dpr = devicePixelRatio || 1;
    const w = wrap.clientWidth;
    const h = wrap.clientHeight;
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);

    const n = model.activity.length;
    if (n === 0) return;
    let max = 1;
    for (const a of model.activity) max = Math.max(max, a.commits);

    const bw = w / n;
    // past = amber sediment, future = faint
    for (let i = 0; i < n; i++) {
      const v = model.activity[i].commits / max;
      const bh = Math.max(v > 0 ? 2 : 0, v * (h - 14));
      ctx.fillStyle = i <= timeIdx ? "#c98d45" : "#3a3126";
      ctx.fillRect(i * bw, h - bh - 6, Math.max(1, bw - 0.5), bh);
    }
    // cursor
    const cx = (timeIdx + 0.5) * bw;
    ctx.strokeStyle = "#ece3d2";
    ctx.lineWidth = 1.5;
    ctx.beginPath();
    ctx.moveTo(cx, 2);
    ctx.lineTo(cx, h - 2);
    ctx.stroke();
  });

  function idxFromEvent(e: MouseEvent): number {
    if (!model) return 0;
    const r = canvas.getBoundingClientRect();
    const frac = Math.min(1, Math.max(0, (e.clientX - r.left) / r.width));
    return Math.min(model.buckets.length - 1, Math.floor(frac * model.buckets.length));
  }
</script>

<div class="timeline">
  <button class="play" onclick={ontoggle} title={playing ? "Pause" : "Play history"}>
    {playing ? "❚❚" : "▶"}
  </button>
  <div
    class="tl-canvas-wrap"
    bind:this={wrap}
    onmousedown={(e) => {
      dragging = true;
      timeIdx = idxFromEvent(e);
    }}
    onmousemove={(e) => dragging && (timeIdx = idxFromEvent(e))}
    onmouseup={() => (dragging = false)}
    onmouseleave={() => (dragging = false)}
    role="slider"
    aria-valuenow={timeIdx}
    tabindex="0"
    onkeydown={(e) => {
      if (!model) return;
      if (e.key === "ArrowRight") timeIdx = Math.min(model.buckets.length - 1, timeIdx + 1);
      if (e.key === "ArrowLeft") timeIdx = Math.max(0, timeIdx - 1);
    }}
  >
    <canvas bind:this={canvas}></canvas>
  </div>
  <div class="tl-date">
    <b>{dateOf}</b>
    {model ? `bucket ${timeIdx + 1}/${model.buckets.length}` : ""}
  </div>
</div>

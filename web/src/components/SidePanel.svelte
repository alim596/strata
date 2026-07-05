<script lang="ts">
  import type { Insights, Model, ModelFile } from "../lib/api";
  import type { ColorMode } from "../lib/scene";

  let {
    model,
    insights,
    selected,
    mode,
    onselect,
  }: {
    model: Model | null;
    insights: Insights | null;
    selected: ModelFile | null;
    mode: ColorMode;
    onselect: (fileId: number) => void;
  } = $props();

  let sparkEl = $state<HTMLCanvasElement | null>(null);

  const coupledOfSelected = $derived.by(() => {
    if (!selected || !insights) return [];
    return insights.coupling
      .filter((c) => c.a === selected.id || c.b === selected.id)
      .map((c) => ({
        otherId: c.a === selected.id ? c.b : c.a,
        path: c.a === selected.id ? c.pathB : c.pathA,
        support: c.support,
        confidence: c.confidence,
      }));
  });

  // churn sparkline for the selected file
  $effect(() => {
    const el = sparkEl;
    if (!el || !selected || !model) return;
    const ctx = el.getContext("2d")!;
    const dpr = devicePixelRatio || 1;
    const w = el.clientWidth;
    const h = el.clientHeight;
    el.width = w * dpr;
    el.height = h * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);
    const n = model.buckets.length;
    const per = new Float64Array(n);
    let max = 1;
    for (const [b, a, d] of selected.events) {
      per[b] += a + d;
      max = Math.max(max, per[b]);
    }
    ctx.fillStyle = "#c98d45";
    const bw = w / n;
    for (let i = 0; i < n; i++) {
      if (per[i] === 0) continue;
      const bh = Math.max(1.5, (per[i] / max) * h);
      ctx.fillRect(i * bw, h - bh, Math.max(1, bw), bh);
    }
  });

  function authorName(idx: number): string {
    return model?.authors[idx] ?? "?";
  }
</script>

<div class="side">
  {#if selected}
    <div class="section file-detail">
      <h3>File record</h3>
      <div class="path">{selected.path}</div>
      <canvas class="sparkline" bind:this={sparkEl}></canvas>
      <div class="kv"><span>commits</span><b>{selected.commits}</b></div>
      <div class="kv"><span>lines churned</span><b>{selected.churn.toLocaleString()}</b></div>
      <div class="kv">
        <span>status</span>
        <b>{selected.deleted === -1 ? "alive" : "deleted"}</b>
      </div>
      {#each selected.authors as a (a.a)}
        <div class="kv"><span>{authorName(a.a)}</span><b>{a.c} commits</b></div>
      {/each}
      {#if coupledOfSelected.length > 0}
        <h3 style="margin-top:16px">Changes with</h3>
        {#each coupledOfSelected as c (c.otherId)}
          <div class="ins-row" onclick={() => onselect(c.otherId)} role="button" tabindex="0" onkeydown={(e) => e.key === "Enter" && onselect(c.otherId)}>
            <span class="path">{c.path}</span>
            <span class="val">×{c.support}</span>
          </div>
        {/each}
        <div class="mini-note">golden outlines on the map — hidden architecture the folder tree doesn't show</div>
      {/if}
    </div>
  {:else if insights}
    <div class="section">
      <h3>Hotspots</h3>
      {#each insights.hotspots.slice(0, 8) as hs (hs.fileId)}
        <div class="ins-row" onclick={() => onselect(hs.fileId)} role="button" tabindex="0" onkeydown={(e) => e.key === "Enter" && onselect(hs.fileId)}>
          <span class="path">{hs.path}</span>
          <span class="val">{hs.score.toFixed(2)}</span>
        </div>
      {/each}
      <div class="mini-note">recency-weighted churn — where the next bug statistically lives</div>
    </div>

    <div class="section">
      <h3>Change couples</h3>
      {#each insights.coupling.slice(0, 6) as c, i (i)}
        <div class="ins-row" onclick={() => onselect(c.a)} role="button" tabindex="0" onkeydown={(e) => e.key === "Enter" && onselect(c.a)}>
          <span class="path">{c.pathA} ↔ {c.pathB}</span>
          <span class="val">×{c.support}</span>
        </div>
      {/each}
      <div class="mini-note">files that change together — coupling the directory tree hides</div>
    </div>

    <div class="section">
      <h3>Bus factor</h3>
      {#each insights.busFactor.slice(0, 6) as b (b.fileId)}
        <div class="ins-row" onclick={() => onselect(b.fileId)} role="button" tabindex="0" onkeydown={(e) => e.key === "Enter" && onselect(b.fileId)}>
          <span class="path">{b.path}</span>
          <span class="val">{Math.round(b.share * 100)}% one person</span>
        </div>
      {/each}
      <div class="mini-note">high-churn files owned overwhelmingly by a single author</div>
    </div>

    {#if mode === "age"}
      <div class="legend">
        <span class="lab">new</span>
        {#each ["#f0cd8a", "#dfb06a", "#c69354", "#a87844", "#875e37", "#67482c"] as c (c)}
          <span class="cell" style={`background:${c}`}></span>
        {/each}
        <span class="lab">old</span>
      </div>
    {/if}
    <div class="mini-note" style="margin-top:14px">
      click any file on the map for its record · press play to watch the repo form
    </div>
  {/if}
</div>

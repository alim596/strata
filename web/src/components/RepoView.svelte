<script lang="ts">
  import { getInsights, getMeta, getModel, type Insights, type Model, type ModelFile, type RepoMeta } from "../lib/api";
  import { Scene, type ColorMode } from "../lib/scene";
  import Timeline from "./Timeline.svelte";
  import SidePanel from "./SidePanel.svelte";

  let { id }: { id: string } = $props();

  let meta = $state<RepoMeta | null>(null);
  let model = $state<Model | null>(null);
  let insights = $state<Insights | null>(null);
  let scene: Scene | null = null;

  let mapEl = $state<HTMLDivElement>();
  let canvas: HTMLCanvasElement;

  let timeIdx = $state(0);
  let mode = $state<ColorMode>("age");
  let playing = $state(false);
  let selected = $state<ModelFile | null>(null);
  let hover = $state<{ file: ModelFile; x: number; y: number } | null>(null);

  const MODES: { id: ColorMode; label: string }[] = [
    { id: "age", label: "AGE" },
    { id: "heat", label: "HEAT" },
    { id: "owner", label: "OWNERS" },
    { id: "lang", label: "LANGUAGE" },
  ];

  const coupledWith = $derived.by(() => {
    const set = new Set<number>();
    if (selected && insights) {
      for (const c of insights.coupling) {
        if (c.a === selected.id) set.add(c.b);
        if (c.b === selected.id) set.add(c.a);
      }
    }
    return set;
  });

  // ---- load ----
  $effect(() => {
    let cancel = false;
    Promise.all([getMeta(id), getModel(id), getInsights(id)]).then(([m, mdl, ins]) => {
      if (cancel) return;
      meta = m;
      model = mdl;
      insights = ins;
      scene = new Scene(mdl, ins);
      timeIdx = mdl.buckets.length - 1;
      requestLayout();
    });
    return () => {
      cancel = true;
    };
  });

  // ---- canvas loop ----
  let needLayout = false;
  function requestLayout() {
    needLayout = true;
  }

  $effect(() => {
    // re-layout when time or mode changes
    void timeIdx;
    void mode;
    requestLayout();
  });

  $effect(() => {
    if (!mapEl) return;
    const host = mapEl;
    const ctx = canvas.getContext("2d")!;
    let raf = 0;
    const dpr = devicePixelRatio || 1;

    const fit = () => {
      const r = host.getBoundingClientRect();
      canvas.width = r.width * dpr;
      canvas.height = r.height * dpr;
      scene?.resize(r.width, r.height);
      requestLayout();
    };
    const ro = new ResizeObserver(fit);
    ro.observe(host);
    fit();

    const loop = () => {
      raf = requestAnimationFrame(loop);
      if (!scene) return;
      if (needLayout) {
        needLayout = false;
        scene.layout(timeIdx, mode);
      }
      scene.tween();
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      scene.render(ctx, selected?.id ?? null, coupledWith);
    };
    loop();
    return () => {
      cancelAnimationFrame(raf);
      ro.disconnect();
    };
  });

  // ---- playback ----
  $effect(() => {
    if (!playing || !model) return;
    const iv = setInterval(() => {
      if (!model) return;
      if (timeIdx >= model.buckets.length - 1) {
        playing = false;
      } else {
        timeIdx += 1;
      }
    }, 80);
    return () => clearInterval(iv);
  });

  function onMapMove(e: MouseEvent) {
    if (!scene) return;
    const r = canvas.getBoundingClientRect();
    const n = scene.hit(e.clientX - r.left, e.clientY - r.top);
    hover = n ? { file: n.file, x: e.clientX - r.left, y: e.clientY - r.top } : null;
  }

  function onMapClick() {
    selected = hover ? hover.file : null;
  }

  function selectFile(fileId: number) {
    const f = model?.files[fileId];
    if (f) selected = f;
  }

  function playFromStart() {
    if (!model) return;
    if (!playing && timeIdx >= model.buckets.length - 1) timeIdx = 0;
    playing = !playing;
  }
</script>

<div class="repo">
  <div class="topbar">
    <a class="home" href="#/">STR<b>A</b>TA</a>
    {#if meta}
      <span class="repo-name">{meta.name}</span>
      <span class="stats">
        {meta.commits.toLocaleString()} commits · {meta.files.toLocaleString()} living files ·
        {meta.authors} authors · {Math.round(meta.spanDays / 365 * 10) / 10}y of history
      </span>
    {/if}
    <div class="modes">
      {#each MODES as m (m.id)}
        <button class:on={mode === m.id} onclick={() => (mode = m.id)}>{m.label}</button>
      {/each}
    </div>
  </div>

  <div class="map-area" bind:this={mapEl} onmousemove={onMapMove} onmouseleave={() => (hover = null)} onclick={onMapClick} role="presentation">
    <canvas bind:this={canvas}></canvas>
    {#if hover}
      <div class="tooltip" style={`left:${Math.min(hover.x + 14, (mapEl?.clientWidth ?? 400) - 280)}px; top:${hover.y + 14}px`}>
        <div class="path">{hover.file.path}</div>
        <div class="sub">
          {hover.file.commits} commits · {hover.file.churn.toLocaleString()} lines churned
          {#if hover.file.deleted !== -1}· deleted{/if}
        </div>
      </div>
    {/if}
  </div>

  <SidePanel {model} {insights} {selected} {mode} onselect={selectFile} />

  <Timeline {model} bind:timeIdx {playing} ontoggle={playFromStart} />
</div>

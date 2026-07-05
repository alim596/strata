<script lang="ts">
  import { analyze, listRepos, watchJob, type JobUpdate, type RepoMeta } from "../lib/api";

  let url = $state("https://github.com/expressjs/express");
  let busy = $state(false);
  let error = $state<string | null>(null);
  let progress = $state<JobUpdate | null>(null);
  let repos = $state<RepoMeta[]>([]);

  listRepos().then((r) => (repos = r)).catch(() => {});

  async function go() {
    error = null;
    progress = null;
    busy = true;
    try {
      const { id, cached } = await analyze(url.trim());
      if (cached) {
        location.hash = `#/r/${id}`;
        return;
      }
      const stop = watchJob(id, (u) => {
        progress = u;
        if (u.status === "done") {
          stop();
          location.hash = `#/r/${id}`;
        } else if (u.status === "error") {
          stop();
          error = u.error ?? "analysis failed";
          busy = false;
        }
      });
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
      busy = false;
    }
  }

  function ago(unix: number): string {
    const d = Math.floor((Date.now() / 1000 - unix) / 86400);
    return d === 0 ? "today" : d === 1 ? "yesterday" : `${d}d ago`;
  }
</script>

<div class="landing">
  <div class="landing-inner">
    <h1 class="brand">STR<span class="layer">A</span>TA</h1>
    <p class="tagline">
      Every codebase is a landscape. Paste a repository and watch
      {new Date().getFullYear() - 2008}+ years of it form — then dig for the risks.
    </p>

    <div class="url-row">
      <input
        type="text"
        bind:value={url}
        placeholder="https://github.com/owner/repo"
        onkeydown={(e) => e.key === "Enter" && !busy && go()}
        spellcheck="false"
      />
      <button onclick={go} disabled={busy}>{busy ? "excavating…" : "Excavate"}</button>
    </div>
    <div class="hint">public repos on github.com · gitlab.com · bitbucket.org · codeberg.org — history only, no code is read</div>

    {#if error}<div class="error">{error}</div>{/if}

    {#if progress && progress.status !== "done"}
      <div class="progress-box">
        <div class="progress-line">
          <span class="stage"><span class="spinner">◈</span> {progress.status}</span>
          <span class="detail">{progress.detail ?? "…"}</span>
        </div>
      </div>
    {/if}

    {#if repos.length > 0}
      <div class="dig-list">
        <h2>Previous excavations</h2>
        {#each repos as r (r.id)}
          <a class="dig-row" href={`#/r/${r.id}`}>
            <span class="name">{r.name}</span>
            <span class="meta">
              {r.commits.toLocaleString()} commits · {r.files.toLocaleString()} files ·
              {r.authors.toLocaleString()} authors · {ago(r.analyzedAt)}
            </span>
          </a>
        {/each}
      </div>
    {/if}
  </div>
</div>

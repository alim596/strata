# STRATA

[![CI](https://github.com/alim596/strata/actions/workflows/ci.yml/badge.svg)](https://github.com/alim596/strata/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Every codebase is a landscape. Strata lets you watch it form — then dig for the risks.**

Paste any public repository URL. Strata ingests its entire history in seconds, renders it
as a living treemap where files appear, grow, and erode as you **drag through years of
development**, and mines the history for what engineering teams actually pay money to
know: where the next bug statistically lives, which files secretly change together, and
which knowledge would leave with one person.

![Express.js as geology: 17 years of history as sediment-colored territories, insights on the right, activity timeline below](docs/img/map-age.png)

Press play and 17 years of Express.js form in thirty seconds. Scrub back to 2015 and the
whole landscape turns young:

![The same repository scrubbed back to May 2015 — different layout, young sediment everywhere](docs/img/map-2015.png)

Switch to HEAT and select a hotspot: churn burns ember against dormant rock, and golden
coupling lines reveal architecture no directory tree shows — `package.json` changing in
lockstep with `History.md` 720 times is the release ritual, visible:

![Heat mode with package.json selected: file record with ownership history, coupling lines drawn across the map](docs/img/map-heat.png)

## What the mining finds (the useful part)

- **Hotspots** — recency-decayed change frequency × lifetime churn (the CodeScene-style
  "where will the next bug be" heuristic). On Express it correctly surfaces
  `lib/response.js` as the hottest source file.
- **Temporal coupling** — co-change mining with support/confidence over path histories,
  mega-commits excluded so refactors don't fabricate coupling. Finds
  `lib/router/index.js ↔ lib/router/route.js` (real architecture) and
  `ci.yml ↔ legacy.yml` at 0.97 confidence (they always change together).
- **Bus factor** — high-churn files where one author owns ≥72% of commits: the
  knowledge-risk list.
- The file record shows ownership history — on Express you can watch the
  TJ Holowaychuk → Douglas Wilson maintainership handover in the numbers.

## How it's fast (the engineering part)

**Ingestion** shells out to real git with two tricks:

1. **Partial clone with a 128KB blob cap** (`--filter=blob:limit=131072`): all
   source-sized blobs arrive upfront in a single pack so `--numstat` diffs locally;
   large binaries are skipped. (First attempt was `blob:none` — measured, it degenerates
   into thousands of lazy per-diff fetches because numstat needs contents. The fix and
   the lesson are both in the git history of this repo.)
2. **One streaming `git log` pass** — numstat + rename following (both `{a => b}` brace
   and `a => b` arrow forms) + deletions via `--summary`, parsed line-by-line with
   constant memory. No per-commit subprocesses.

Express.js — 5,669 commits, 388 authors, 17 years — ingests, models, and mines in
**~10 seconds** on a laptop, then caches; reopening is instant.

**The model** is temporal: adaptive calendar buckets (≤400 for any history length), file
lifecycles that survive renames, per-bucket churn events, author attribution.

**The frontend** (Svelte 5, no chart libraries) hand-implements the **squarified treemap**
(Bruls et al., 2000) with one deliberate deviation: items keep path order rather than
value order, trading aspect ratio for **layout stability across time** — a file stays in
its neighborhood as it grows, which is what makes the animation readable. Canvas
rendering with tweened transitions, O(log n) mass lookups per file per frame via
per-file cumulative-churn prefix sums, smallest-rect hit testing, four color modes.
The whole app is 60KB of JavaScript.

## Run it

Prerequisites: Go 1.24+, Node 20+, git on PATH.

```bash
# 1. the analysis server on :8110
cd server
go run ./cmd/strata

# 2. the UI on :5183
cd web
npm install && npm run dev
```

Open http://localhost:5183, paste a repository, press **Excavate**. Guards for public
instances: https-only forge allowlist, 60k-commit cap, clone/parse timeouts, no code
contents ever read — history metadata only.

## Layout

```
server/
  cmd/strata/          API, WebSocket progress, SPA hosting
  internal/ingest/     partial clone + streaming log parser (+ synthetic-repo e2e test)
  internal/model/      temporal model builder + mining (hotspots/coupling/bus factor)
  internal/jobs/       async analyses, progress fan-out, disk cache
web/
  src/lib/treemap.ts   squarified treemap, hand-implemented
  src/lib/scene.ts     layout + tweening + canvas renderer + hit testing
  src/components/      landing, map view, timeline scrubber, insight panel
```

## Honest limitations

Default branch only (no branch topology); rename tracking follows git's own detection;
per-path identity means a deleted-then-recreated file starts a new lifecycle; insights
are heuristics — they point fingers, humans convict. All deliberate v1 scope.

## License

MIT — see [LICENSE](LICENSE). Part of a systems portfolio:
[Meridian](https://github.com/alim596/meridian) ·
[Quorum](https://github.com/alim596/quorum) ·
[Argus](https://github.com/alim596/argus).

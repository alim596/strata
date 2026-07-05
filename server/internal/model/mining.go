package model

import (
	"math"
	"sort"

	"github.com/alim596/strata/internal/ingest"
)

// Insights are the "so what" layer: where the risk concentrates.
type Insights struct {
	Hotspots  []Hotspot  `json:"hotspots"`
	Coupling  []Coupling `json:"coupling"`
	BusFactor []BusRisk  `json:"busFactor"`
	Languages []LangStat `json:"languages"`
}

// Hotspot ranks files by recency-weighted change frequency scaled by lifetime
// churn — the classic "where will the next bug be" heuristic.
type Hotspot struct {
	FileID int     `json:"fileId"`
	Path   string  `json:"path"`
	Score  float64 `json:"score"` // normalized 0..1
	Commits int    `json:"commits"`
	Churn  int     `json:"churn"`
}

// Coupling is a pair of files that change together suspiciously often —
// architecture the directory tree doesn't show.
type Coupling struct {
	A          int     `json:"a"` // file IDs
	B          int     `json:"b"`
	PathA      string  `json:"pathA"`
	PathB      string  `json:"pathB"`
	Support    int     `json:"support"`    // co-changes
	Confidence float64 `json:"confidence"` // support / min(changes)
}

// BusRisk flags files owned overwhelmingly by one person.
type BusRisk struct {
	FileID int     `json:"fileId"`
	Path   string  `json:"path"`
	Author string  `json:"author"`
	Share  float64 `json:"share"`
	Commits int    `json:"commits"`
}

type LangStat struct {
	Ext   string `json:"ext"`
	Files int    `json:"files"`
	Churn int    `json:"churn"`
}

const (
	maxCommitFilesForCoupling = 30 // mega-commits say nothing about design
	minCouplingSupport        = 5
	minCouplingConfidence     = 0.45
	minBusCommits             = 8
	minBusShare               = 0.72
)

// Mine derives insights. It needs the raw commits again (for co-change
// pairs) plus the built model (for identities and totals).
func Mine(m *Model, commits []ingest.Commit) *Insights {
	ins := &Insights{}
	if len(commits) == 0 || len(m.Files) == 0 {
		return ins
	}
	byPath := map[string]int{}
	for i := range m.Files {
		if m.Files[i].Deleted == -1 {
			byPath[m.Files[i].Path] = m.Files[i].ID
		}
	}

	// ---- hotspots: exp-decay over commit recency ----
	first, last := commits[0].TS, commits[len(commits)-1].TS
	tau := float64(last-first) / 4
	if tau < 86400 {
		tau = 86400
	}
	score := make([]float64, len(m.Files))
	// replay path->current id the same way Build does, so scores follow renames
	type pathTracker struct{ id int }
	livePath := map[string]*pathTracker{}
	nextID := 0
	for _, c := range commits {
		w := math.Exp(-float64(last-c.TS) / tau)
		for _, fc := range c.Files {
			if fc.Path == "" {
				continue
			}
			if fc.OldPath != "" && fc.OldPath != fc.Path {
				if t, ok := livePath[fc.OldPath]; ok {
					delete(livePath, fc.OldPath)
					livePath[fc.Path] = t
				}
			}
			t, ok := livePath[fc.Path]
			if !ok {
				t = &pathTracker{id: nextID}
				nextID++
				livePath[fc.Path] = t
			}
			if t.id < len(score) {
				score[t.id] += w
			}
		}
		for _, dp := range c.Deleted {
			delete(livePath, dp)
		}
	}
	var maxS float64
	for i := range m.Files {
		if m.Files[i].Deleted == -1 {
			score[i] *= math.Log1p(float64(m.Files[i].Churn))
			if score[i] > maxS {
				maxS = score[i]
			}
		} else {
			score[i] = 0
		}
	}
	if maxS > 0 {
		var hs []Hotspot
		for i := range m.Files {
			if score[i] > 0 {
				hs = append(hs, Hotspot{
					FileID: m.Files[i].ID, Path: m.Files[i].Path,
					Score: score[i] / maxS, Commits: m.Files[i].Commits, Churn: m.Files[i].Churn,
				})
			}
		}
		sort.Slice(hs, func(i, j int) bool { return hs[i].Score > hs[j].Score })
		if len(hs) > 15 {
			hs = hs[:15]
		}
		ins.Hotspots = hs
	}

	// ---- temporal coupling over alive-file pairs ----
	// Both support and confidence are counted by *path*, not identity:
	// a path that was deleted and re-created keeps one consistent history
	// here, so confidence stays a true ratio in [0, 1].
	pair := map[[2]int]int{}
	touches := map[int]int{} // alive file id -> total path touches
	for _, c := range commits {
		for _, fc := range c.Files {
			if id, ok := byPath[fc.Path]; ok {
				touches[id]++
			}
		}
		if len(c.Files) < 2 || len(c.Files) > maxCommitFilesForCoupling {
			continue
		}
		var ids []int
		seen := map[int]bool{}
		for _, fc := range c.Files {
			if id, ok := byPath[fc.Path]; ok && !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		sort.Ints(ids)
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				pair[[2]int{ids[i], ids[j]}]++
			}
		}
	}
	for k, support := range pair {
		if support < minCouplingSupport {
			continue
		}
		fa, fb := &m.Files[k[0]], &m.Files[k[1]]
		minC := touches[k[0]]
		if touches[k[1]] < minC {
			minC = touches[k[1]]
		}
		if minC == 0 {
			continue
		}
		conf := float64(support) / float64(minC)
		if conf < minCouplingConfidence {
			continue
		}
		ins.Coupling = append(ins.Coupling, Coupling{
			A: fa.ID, B: fb.ID, PathA: fa.Path, PathB: fb.Path,
			Support: support, Confidence: conf,
		})
	}
	sort.Slice(ins.Coupling, func(i, j int) bool {
		a, b := ins.Coupling[i], ins.Coupling[j]
		return float64(a.Support)*a.Confidence > float64(b.Support)*b.Confidence
	})
	if len(ins.Coupling) > 40 {
		ins.Coupling = ins.Coupling[:40]
	}

	// ---- bus factor ----
	for i := range m.Files {
		f := &m.Files[i]
		if f.Deleted != -1 || f.Commits < minBusCommits || len(f.Authors) == 0 {
			continue
		}
		share := float64(f.Authors[0].Commits) / float64(f.Commits)
		if share >= minBusShare {
			ins.BusFactor = append(ins.BusFactor, BusRisk{
				FileID: f.ID, Path: f.Path,
				Author: m.Authors[f.Authors[0].Author],
				Share:  share, Commits: f.Commits,
			})
		}
	}
	sort.Slice(ins.BusFactor, func(i, j int) bool {
		a, b := ins.BusFactor[i], ins.BusFactor[j]
		return a.Share*float64(a.Commits) > b.Share*float64(b.Commits)
	})
	if len(ins.BusFactor) > 15 {
		ins.BusFactor = ins.BusFactor[:15]
	}

	// ---- language mix (alive files) ----
	lang := map[string]*LangStat{}
	for i := range m.Files {
		f := &m.Files[i]
		if f.Deleted != -1 {
			continue
		}
		ls := lang[f.Ext]
		if ls == nil {
			ls = &LangStat{Ext: f.Ext}
			lang[f.Ext] = ls
		}
		ls.Files++
		ls.Churn += f.Churn
	}
	for _, ls := range lang {
		ins.Languages = append(ins.Languages, *ls)
	}
	sort.Slice(ins.Languages, func(i, j int) bool { return ins.Languages[i].Churn > ins.Languages[j].Churn })
	if len(ins.Languages) > 12 {
		ins.Languages = ins.Languages[:12]
	}
	return ins
}

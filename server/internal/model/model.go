// Package model folds the raw commit stream into the compact temporal model
// the frontend animates: time buckets, file lifecycles (created → churn
// events → optional deletion), author attribution, and per-bucket activity.
package model

import (
	"path"
	"sort"
	"strings"

	"github.com/alim596/strata/internal/ingest"
)

const targetBuckets = 360

type File struct {
	ID      int      `json:"id"`
	Path    string   `json:"path"`
	Ext     string   `json:"ext"`
	Created int      `json:"created"`           // bucket index
	Deleted int      `json:"deleted"`           // bucket index, -1 = alive
	Events  [][3]int `json:"events"`            // [bucket, adds, dels], ascending
	Commits int      `json:"commits"`
	Churn   int      `json:"churn"`             // adds+dels lifetime
	Authors []AuthorShare `json:"authors"`      // top contributors
}

type AuthorShare struct {
	Author  int `json:"a"` // index into Model.Authors
	Commits int `json:"c"`
}

type Activity struct {
	Commits int `json:"commits"`
	Adds    int `json:"adds"`
	Dels    int `json:"dels"`
}

type Model struct {
	Buckets      []int64    `json:"buckets"` // bucket start, unix seconds
	BucketDays   int        `json:"bucketDays"`
	Files        []File     `json:"files"`
	Authors      []string   `json:"authors"`
	Activity     []Activity `json:"activity"`
	TotalCommits int        `json:"totalCommits"`
}

// fileState carries the mutable build state per live path.
type fileState struct {
	file        *File
	authorCount map[int]int
}

// Build folds commits (oldest-first) into the temporal model.
func Build(commits []ingest.Commit) *Model {
	m := &Model{}
	if len(commits) == 0 {
		return m
	}
	m.TotalCommits = len(commits)
	m.Buckets, m.BucketDays = makeBuckets(commits[0].TS, commits[len(commits)-1].TS)
	m.Activity = make([]Activity, len(m.Buckets))

	authorIdx := map[string]int{}
	author := func(name string) int {
		if i, ok := authorIdx[name]; ok {
			return i
		}
		authorIdx[name] = len(m.Authors)
		m.Authors = append(m.Authors, name)
		return len(m.Authors) - 1
	}

	live := map[string]*fileState{} // current path -> state
	var all []*fileState

	bucketOf := func(ts int64) int {
		i := sort.Search(len(m.Buckets), func(i int) bool { return m.Buckets[i] > ts }) - 1
		if i < 0 {
			i = 0
		}
		return i
	}

	for _, c := range commits {
		b := bucketOf(c.TS)
		ai := author(c.Author)
		act := &m.Activity[b]
		act.Commits++

		for _, fc := range c.Files {
			if fc.Path == "" {
				continue
			}
			// rename: move identity to the new path
			if fc.OldPath != "" && fc.OldPath != fc.Path {
				if st, ok := live[fc.OldPath]; ok {
					delete(live, fc.OldPath)
					st.file.Path = fc.Path
					st.file.Ext = extOf(fc.Path)
					live[fc.Path] = st
				}
			}
			st, ok := live[fc.Path]
			if !ok {
				f := &File{
					ID: len(all), Path: fc.Path, Ext: extOf(fc.Path),
					Created: b, Deleted: -1,
				}
				st = &fileState{file: f, authorCount: map[int]int{}}
				live[fc.Path] = st
				all = append(all, st)
			}
			f := st.file
			f.Commits++
			f.Churn += fc.Adds + fc.Dels
			st.authorCount[ai]++
			act.Adds += fc.Adds
			act.Dels += fc.Dels
			if n := len(f.Events); n > 0 && f.Events[n-1][0] == b {
				f.Events[n-1][1] += fc.Adds
				f.Events[n-1][2] += fc.Dels
			} else {
				f.Events = append(f.Events, [3]int{b, fc.Adds, fc.Dels})
			}
		}
		for _, dp := range c.Deleted {
			if st, ok := live[dp]; ok {
				st.file.Deleted = b
				delete(live, dp)
			}
		}
	}

	m.Files = make([]File, len(all))
	for i, st := range all {
		// materialize top-4 authors per file
		type ac struct{ a, c int }
		var acs []ac
		for a, c := range st.authorCount {
			acs = append(acs, ac{a, c})
		}
		sort.Slice(acs, func(x, y int) bool { return acs[x].c > acs[y].c })
		if len(acs) > 4 {
			acs = acs[:4]
		}
		for _, x := range acs {
			st.file.Authors = append(st.file.Authors, AuthorShare{Author: x.a, Commits: x.c})
		}
		m.Files[i] = *st.file
	}
	return m
}

// makeBuckets picks the smallest calendar-ish granularity that keeps the
// bucket count under target: day → week → month → span/target.
func makeBuckets(first, last int64) ([]int64, int) {
	const day = 86_400
	span := last - first
	if span < day {
		span = day
	}
	width := int64(day)
	days := 1
	for _, w := range []struct {
		sec  int64
		days int
	}{{day, 1}, {7 * day, 7}, {30 * day, 30}, {90 * day, 90}} {
		width, days = w.sec, w.days
		if span/w.sec <= targetBuckets {
			break
		}
	}
	start := first - (first % day)
	var buckets []int64
	for t := start; t <= last; t += width {
		buckets = append(buckets, t)
	}
	return buckets, days
}

func extOf(p string) string {
	e := strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
	if e == "" {
		base := strings.ToLower(path.Base(p))
		return base // Makefile, Dockerfile, LICENSE …
	}
	return e
}

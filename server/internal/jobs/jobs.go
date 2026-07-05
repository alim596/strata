// Package jobs runs analyses asynchronously: clone → parse → build → mine →
// persist, with live progress fanned out to WebSocket subscribers and
// results cached on disk keyed by repository URL. Re-opening an analyzed
// repo is instant; a force flag re-analyzes.
package jobs

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/alim596/strata/internal/ingest"
	"github.com/alim596/strata/internal/model"
)

type Status string

const (
	StatusQueued  Status = "queued"
	StatusCloning Status = "cloning"
	StatusParsing Status = "parsing"
	StatusMining  Status = "mining"
	StatusDone    Status = "done"
	StatusError   Status = "error"
)

type Update struct {
	ID     string `json:"id"`
	Status Status `json:"status"`
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
}

type Meta struct {
	ID         string `json:"id"`
	URL        string `json:"url"`
	Name       string `json:"name"`
	Head       string `json:"head"`
	AnalyzedAt int64  `json:"analyzedAt"`
	Commits    int    `json:"commits"`
	Files      int    `json:"files"`   // alive at head
	Authors    int    `json:"authors"`
	SpanDays   int    `json:"spanDays"`
}

type job struct {
	mu     sync.Mutex
	update Update
	subs   map[chan Update]struct{}
}

func (j *job) set(u Update) {
	j.mu.Lock()
	j.update = u
	for ch := range j.subs {
		select {
		case ch <- u:
		default:
		}
	}
	j.mu.Unlock()
}

type Manager struct {
	mu      sync.Mutex
	jobs    map[string]*job
	dataDir string
	sem     chan struct{}
	limits  ingest.Limits
}

func NewManager(dataDir string, concurrent int) (*Manager, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	if concurrent < 1 {
		concurrent = 2
	}
	return &Manager{
		jobs:    map[string]*job{},
		dataDir: dataDir,
		sem:     make(chan struct{}, concurrent),
	}, nil
}

// Canonical normalizes a repo URL so cache keys are stable.
func Canonical(url string) string {
	u := strings.TrimSpace(strings.ToLower(url))
	u = strings.TrimSuffix(u, "/")
	u = strings.TrimSuffix(u, ".git")
	return u
}

func IDFor(url string) string {
	h := sha1.Sum([]byte(Canonical(url)))
	return hex.EncodeToString(h[:])[:12]
}

func nameFor(url string) string {
	parts := strings.Split(Canonical(url), "/")
	if len(parts) >= 2 {
		return parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
	return url
}

func (m *Manager) dir(id string) string { return filepath.Join(m.dataDir, id) }

// Analyze starts (or short-circuits) an analysis. Returns the job id and
// whether the result was already cached.
func (m *Manager) Analyze(url string, force bool) (string, bool, error) {
	if err := ingest.ValidateURL(url); err != nil {
		return "", false, err
	}
	id := IDFor(url)

	if !force {
		if _, err := os.Stat(filepath.Join(m.dir(id), "meta.json")); err == nil {
			return id, true, nil
		}
	}

	m.mu.Lock()
	if j, running := m.jobs[id]; running {
		j.mu.Lock()
		st := j.update.Status
		j.mu.Unlock()
		if st != StatusDone && st != StatusError {
			m.mu.Unlock()
			return id, false, nil // already in flight
		}
	}
	j := &job{subs: map[chan Update]struct{}{}}
	j.update = Update{ID: id, Status: StatusQueued}
	m.jobs[id] = j
	m.mu.Unlock()

	go m.run(id, url, j)
	return id, false, nil
}

func (m *Manager) run(id, url string, j *job) {
	m.sem <- struct{}{}
	defer func() { <-m.sem }()

	fail := func(err error) {
		j.set(Update{ID: id, Status: StatusError, Error: err.Error()})
	}
	progress := func(stage, detail string) {
		st := StatusCloning
		if stage == "parse" {
			st = StatusParsing
		}
		j.set(Update{ID: id, Status: st, Detail: detail})
	}

	ctx := context.Background()
	tmp, err := os.MkdirTemp("", "strata-clone-*")
	if err != nil {
		fail(err)
		return
	}
	defer os.RemoveAll(tmp)
	cloneDir := filepath.Join(tmp, "repo")

	head, err := ingest.Clone(ctx, url, cloneDir, m.limits, progress)
	if err != nil {
		fail(err)
		return
	}
	commits, err := ingest.History(ctx, cloneDir, m.limits, progress)
	if err != nil {
		fail(err)
		return
	}
	if len(commits) == 0 {
		fail(fmt.Errorf("no commits found on the default branch"))
		return
	}

	j.set(Update{ID: id, Status: StatusMining, Detail: "building temporal model & mining insights"})
	mdl := model.Build(commits)
	ins := model.Mine(mdl, commits)

	alive := 0
	for i := range mdl.Files {
		if mdl.Files[i].Deleted == -1 {
			alive++
		}
	}
	meta := Meta{
		ID: id, URL: Canonical(url), Name: nameFor(url), Head: head,
		AnalyzedAt: time.Now().Unix(), Commits: len(commits),
		Files: alive, Authors: len(mdl.Authors),
		SpanDays: int((commits[len(commits)-1].TS - commits[0].TS) / 86_400),
	}

	dir := m.dir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
		return
	}
	for name, v := range map[string]any{
		"model.json": mdl, "insights.json": ins, "meta.json": meta,
	} {
		b, err := json.Marshal(v)
		if err != nil {
			fail(err)
			return
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			fail(err)
			return
		}
	}
	j.set(Update{ID: id, Status: StatusDone, Detail: fmt.Sprintf("%d commits · %d files · %d authors", meta.Commits, meta.Files, meta.Authors)})
}

// Snapshot returns the current state of a job (or done if only cached).
func (m *Manager) Snapshot(id string) Update {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if ok {
		j.mu.Lock()
		defer j.mu.Unlock()
		return j.update
	}
	if _, err := os.Stat(filepath.Join(m.dir(id), "meta.json")); err == nil {
		return Update{ID: id, Status: StatusDone}
	}
	return Update{ID: id, Status: StatusError, Error: "unknown job"}
}

// Subscribe streams updates for a job; returns current state immediately.
func (m *Manager) Subscribe(id string) (Update, <-chan Update, func()) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return m.Snapshot(id), nil, func() {}
	}
	ch := make(chan Update, 16)
	j.mu.Lock()
	cur := j.update
	j.subs[ch] = struct{}{}
	j.mu.Unlock()
	return cur, ch, func() {
		j.mu.Lock()
		delete(j.subs, ch)
		j.mu.Unlock()
	}
}

// List returns metadata for every cached analysis, newest first.
func (m *Manager) List() []Meta {
	entries, _ := os.ReadDir(m.dataDir)
	var out []Meta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(m.dataDir, e.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var meta Meta
		if json.Unmarshal(b, &meta) == nil {
			out = append(out, meta)
		}
	}
	for i := 0; i < len(out); i++ {
		for jj := i + 1; jj < len(out); jj++ {
			if out[jj].AnalyzedAt > out[i].AnalyzedAt {
				out[i], out[jj] = out[jj], out[i]
			}
		}
	}
	return out
}

// Artifact opens a stored JSON artifact (model/insights/meta) for streaming.
func (m *Manager) Artifact(id, name string) (*os.File, error) {
	switch name {
	case "model.json", "insights.json", "meta.json":
	default:
		return nil, fmt.Errorf("unknown artifact")
	}
	return os.Open(filepath.Join(m.dir(id), name))
}

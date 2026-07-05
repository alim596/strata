package model

import (
	"testing"

	"github.com/alim596/strata/internal/ingest"
)

func c(ts int64, author string, files []ingest.FileChange, deleted ...string) ingest.Commit {
	return ingest.Commit{Hash: "x", TS: ts, Author: author, Files: files, Deleted: deleted}
}

func fc(path string, adds, dels int) ingest.FileChange {
	return ingest.FileChange{Path: path, Adds: adds, Dels: dels}
}

const day = int64(86_400)

func TestBuildLifecycles(t *testing.T) {
	t0 := int64(1_700_000_000)
	commits := []ingest.Commit{
		c(t0, "ada", []ingest.FileChange{fc("main.go", 100, 0), fc("util.go", 20, 0)}),
		c(t0+day, "ada", []ingest.FileChange{fc("main.go", 10, 5)}),
		c(t0+2*day, "bob", []ingest.FileChange{{Path: "core/util.go", OldPath: "util.go", Adds: 3, Dels: 1}}),
		c(t0+3*day, "ada", nil, "main.go"),
	}
	// deletion commits list the removal in Deleted; git also emits a numstat
	// line for the negative churn — simulate that too
	commits[3].Files = []ingest.FileChange{fc("main.go", 0, 105)}

	m := Build(commits)
	if len(m.Files) != 2 {
		t.Fatalf("files = %d, want 2 (rename must not create a new identity)", len(m.Files))
	}
	var mainF, utilF *File
	for i := range m.Files {
		switch m.Files[i].Path {
		case "main.go":
			mainF = &m.Files[i]
		case "core/util.go":
			utilF = &m.Files[i]
		}
	}
	if mainF == nil || utilF == nil {
		t.Fatalf("paths wrong: %+v", m.Files)
	}
	if mainF.Deleted == -1 {
		t.Fatal("main.go should be marked deleted")
	}
	if utilF.Deleted != -1 {
		t.Fatal("renamed util survives; must be alive")
	}
	if utilF.Commits != 2 {
		t.Fatalf("util commits across rename = %d, want 2", utilF.Commits)
	}
	if mainF.Churn != 100+15+105 {
		t.Fatalf("main churn = %d", mainF.Churn)
	}
	if len(m.Authors) != 2 {
		t.Fatalf("authors = %v", m.Authors)
	}
}

func TestBucketsAdaptive(t *testing.T) {
	// 10 years of history must still stay under the bucket target
	first := int64(1_500_000_000)
	last := first + 10*365*day
	buckets, days := makeBuckets(first, last)
	if len(buckets) > 400 {
		t.Fatalf("buckets = %d (width %dd), want <= 400", len(buckets), days)
	}
	// 3 days of history buckets daily
	buckets, days = makeBuckets(first, first+3*day)
	if days != 1 || len(buckets) < 3 {
		t.Fatalf("short history: %d buckets at %dd", len(buckets), days)
	}
}

func TestMineHotspotsAndCoupling(t *testing.T) {
	t0 := int64(1_700_000_000)
	var commits []ingest.Commit
	// a.go and b.go co-change 10 times (coupled); c.go changes alone 20
	// times, most recently — hotspot
	for i := 0; i < 10; i++ {
		commits = append(commits, c(t0+int64(i)*day, "ada",
			[]ingest.FileChange{fc("a.go", 5, 1), fc("b.go", 4, 1)}))
	}
	for i := 0; i < 20; i++ {
		commits = append(commits, c(t0+int64(10+i)*day, "bob",
			[]ingest.FileChange{fc("c.go", 30, 10)}))
	}
	m := Build(commits)
	ins := Mine(m, commits)

	if len(ins.Hotspots) == 0 || ins.Hotspots[0].Path != "c.go" {
		t.Fatalf("top hotspot = %+v, want c.go", ins.Hotspots)
	}
	found := false
	for _, cp := range ins.Coupling {
		pair := cp.PathA + "+" + cp.PathB
		if pair == "a.go+b.go" || pair == "b.go+a.go" {
			found = true
			if cp.Support != 10 || cp.Confidence < 0.99 {
				t.Fatalf("coupling stats: %+v", cp)
			}
		}
		if cp.Confidence > 1.0001 {
			t.Fatalf("confidence must be a ratio <= 1: %+v", cp)
		}
	}
	if !found {
		t.Fatalf("a.go/b.go coupling not detected: %+v", ins.Coupling)
	}

	// bus factor: c.go is 100% bob with 20 commits
	foundBus := false
	for _, br := range ins.BusFactor {
		if br.Path == "c.go" && br.Author == "bob" && br.Share > 0.99 {
			foundBus = true
		}
	}
	if !foundBus {
		t.Fatalf("bus factor missed c.go: %+v", ins.BusFactor)
	}
}

func TestMineSkipsMegaCommits(t *testing.T) {
	t0 := int64(1_700_000_000)
	// one 40-file commit: no pair from it may appear
	var files []ingest.FileChange
	for i := 0; i < 40; i++ {
		files = append(files, fc(fileName(i), 1, 0))
	}
	var commits []ingest.Commit
	for i := 0; i < 6; i++ { // above support threshold if it counted
		commits = append(commits, c(t0+int64(i)*day, "ada", files))
	}
	m := Build(commits)
	ins := Mine(m, commits)
	if len(ins.Coupling) != 0 {
		t.Fatalf("mega-commit produced coupling: %+v", ins.Coupling[0])
	}
}

func fileName(i int) string {
	return "pkg/file_" + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + ".go"
}

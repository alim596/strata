package ingest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestValidateURL(t *testing.T) {
	good := []string{
		"https://github.com/alim596/meridian",
		"https://github.com/expressjs/express.git",
		"https://gitlab.com/group/project",
		"https://codeberg.org/someone/thing/",
	}
	bad := []string{
		"http://github.com/a/b",        // no TLS
		"git@github.com:a/b.git",       // ssh
		"file:///etc/passwd",           // local
		"https://internal.corp/a/b",     // not allowlisted
		"https://github.com/a/b/tree/x", // deep path
	}
	for _, u := range good {
		if err := ValidateURL(u); err != nil {
			t.Fatalf("rejected valid %q: %v", u, err)
		}
	}
	for _, u := range bad {
		if err := ValidateURL(u); err == nil {
			t.Fatalf("accepted invalid %q", u)
		}
	}
}

func TestParseNumstat(t *testing.T) {
	cases := []struct {
		line     string
		path     string
		old      string
		adds     int
		binary   bool
	}{
		{"12\t3\tsrc/main.go", "src/main.go", "", 12, false},
		{"-\t-\tassets/logo.png", "assets/logo.png", "", 0, true},
		{"5\t1\tsrc/{old => new}/file.go", "src/new/file.go", "src/old/file.go", 5, false},
		{"7\t0\told.go => new.go", "new.go", "old.go", 7, false},
		{"2\t0\tsrc/{ => core}/util.go", "src/core/util.go", "src/util.go", 2, false},
	}
	for _, tc := range cases {
		fc, ok := parseNumstat(tc.line)
		if !ok {
			t.Fatalf("failed to parse %q", tc.line)
		}
		if fc.Path != tc.path || fc.OldPath != tc.old || fc.Adds != tc.adds || fc.Binary != tc.binary {
			t.Fatalf("%q -> %+v", tc.line, fc)
		}
	}
}

// TestHistoryOnSyntheticRepo builds a real git repo with adds, renames, and
// deletions, then verifies the streaming parser sees all of it.
func TestHistoryOnSyntheticRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=ada", "GIT_AUTHOR_EMAIL=a@x",
			"GIT_COMMITTER_NAME=ada", "GIT_COMMITTER_EMAIL=a@x",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}

	run("init", "-q", "-b", "main")
	write("main.go", "package main\nfunc main() {}\n")
	write("util.go", "package main\nvar X = 1\n")
	run("add", ".")
	run("commit", "-q", "-m", "initial")

	write("main.go", "package main\nfunc main() { println(1) }\n")
	run("add", ".")
	run("commit", "-q", "-m", "change main")

	run("mv", "util.go", "helper.go")
	run("commit", "-q", "-m", "rename util")

	run("rm", "-q", "main.go")
	run("commit", "-q", "-m", "delete main")

	commits, err := History(context.Background(), dir, Limits{}, func(string, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 4 {
		t.Fatalf("commits = %d, want 4", len(commits))
	}
	// oldest first
	if len(commits[0].Files) != 2 {
		t.Fatalf("initial commit files = %+v", commits[0].Files)
	}
	// rename detected
	ren := commits[2]
	if len(ren.Files) != 1 || ren.Files[0].OldPath != "util.go" || ren.Files[0].Path != "helper.go" {
		t.Fatalf("rename parse: %+v", ren.Files)
	}
	// deletion captured via --summary
	del := commits[3]
	if len(del.Deleted) != 1 || del.Deleted[0] != "main.go" {
		t.Fatalf("deletion parse: %+v", del.Deleted)
	}
}

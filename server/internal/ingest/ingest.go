// Package ingest turns a git repository URL into a stream of commit
// records. It shells out to the system git — the most battle-tested git
// implementation there is — using two tricks that make whole-history
// analysis fast:
//
//   - partial clone with a blob size cap (--filter=blob:limit=128k): all
//     source-sized blobs arrive upfront in one pack so --numstat can diff
//     locally, while large binaries are skipped and only lazily fetched in
//     the rare diff that touches them. (blob:none would be smaller still,
//     but numstat needs contents — it degenerates into thousands of
//     on-demand fetches. Measured, not guessed.)
//   - a single streaming `git log --numstat` pass, parsed line by line —
//     no per-commit subprocess, no memory proportional to history length.
package ingest

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Commit is one parsed history entry, oldest-first after ingestion.
type Commit struct {
	Hash    string
	TS      int64 // unix seconds
	Author  string
	Files   []FileChange
	Deleted []string // paths removed in this commit (from --summary)
}

type FileChange struct {
	Path    string
	OldPath string // non-empty when this change renamed the file
	Adds    int
	Dels    int
	Binary  bool
}

// Limits keep a public-facing instance honest.
type Limits struct {
	MaxCommits   int           // hard stop while parsing (default 60k)
	CloneTimeout time.Duration // default 3 min
	ParseTimeout time.Duration // default 5 min
}

func (l *Limits) defaults() {
	if l.MaxCommits == 0 {
		l.MaxCommits = 60_000
	}
	if l.CloneTimeout == 0 {
		l.CloneTimeout = 3 * time.Minute
	}
	if l.ParseTimeout == 0 {
		l.ParseTimeout = 5 * time.Minute
	}
}

var urlRe = regexp.MustCompile(`^https://(github\.com|gitlab\.com|bitbucket\.org|codeberg\.org)/[\w.\-]+/[\w.\-]+?(\.git)?/?$`)

// ValidateURL enforces the https-forge allowlist (no ssh, no file://, no
// redirects to internal hosts).
func ValidateURL(url string) error {
	if !urlRe.MatchString(strings.TrimSpace(url)) {
		return fmt.Errorf("only https URLs on github.com, gitlab.com, bitbucket.org, or codeberg.org are supported")
	}
	return nil
}

// Progress callbacks let the job system stream status to the browser.
type Progress func(stage, detail string)

// Clone performs a blobless, single-branch clone into dir.
func Clone(ctx context.Context, url, dir string, limits Limits, progress Progress) (head string, err error) {
	limits.defaults()
	ctx, cancel := context.WithTimeout(ctx, limits.CloneTimeout)
	defer cancel()

	progress("clone", "fetching history (partial clone, blobs ≤128KB)")
	cmd := exec.CommandContext(ctx, "git",
		// keep git from detaching maintenance children: on Windows an
		// inherited pipe handle in a background gc would block us forever
		"-c", "gc.autoDetach=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false",
		"clone", "--filter=blob:limit=131072", "--single-branch", "--no-checkout", "--quiet",
		url, dir)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0", // never hang on credential prompts
		"GIT_LFS_SKIP_SMUDGE=1",
	)
	// Capture stderr via a file, not a pipe: pipes can be inherited by git's
	// child processes and held open past our command's exit.
	errFile, err := os.CreateTemp("", "strata-clone-err-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(errFile.Name())
	defer errFile.Close()
	cmd.Stderr = errFile
	if err := cmd.Run(); err != nil {
		buf, _ := os.ReadFile(errFile.Name())
		msg := firstLine(strings.TrimSpace(string(buf)))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git clone failed: %s", msg)
	}

	rev := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD")
	out, err := rev.Output()
	if err != nil {
		return "", fmt.Errorf("rev-parse failed: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// HeadOf resolves the remote HEAD without cloning — used for cache checks.
func HeadOf(ctx context.Context, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-remote", url, "HEAD")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ls-remote failed (is the URL public?)")
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", fmt.Errorf("no HEAD found")
	}
	return fields[0], nil
}

const logFormat = "@@%H|%at|%aN"

// History streams every first-parent-relevant commit with per-file numstat.
// Commits arrive newest-first from git; we reverse before returning so the
// caller sees time flowing forward.
func History(ctx context.Context, dir string, limits Limits, progress Progress) ([]Commit, error) {
	limits.defaults()
	ctx, cancel := context.WithTimeout(ctx, limits.ParseTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "log",
		"--numstat", "--summary", "--no-merges", "--find-renames",
		"--format="+logFormat)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	var commits []Commit
	var cur *Commit
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 512*1024), 4*1024*1024)

	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "@@"):
			if cur != nil {
				commits = append(commits, *cur)
				if len(commits) >= limits.MaxCommits {
					cmd.Process.Kill()
					return nil, fmt.Errorf("repository exceeds the %d-commit analysis cap", limits.MaxCommits)
				}
				if len(commits)%5000 == 0 {
					progress("parse", fmt.Sprintf("%d commits parsed", len(commits)))
				}
			}
			parts := strings.SplitN(line[2:], "|", 3)
			if len(parts) != 3 {
				cur = nil
				continue
			}
			ts, _ := strconv.ParseInt(parts[1], 10, 64)
			cur = &Commit{Hash: parts[0], TS: ts, Author: parts[2]}
		case line == "":
			// separator
		case strings.HasPrefix(line, " delete mode "):
			if cur != nil {
				// " delete mode 100644 path/to/file"
				if i := strings.Index(line[13:], " "); i >= 0 {
					cur.Deleted = append(cur.Deleted, cleanPath(line[13+i+1:]))
				}
			}
		case strings.HasPrefix(line, " "):
			// other --summary lines (create/rename/mode) — not needed
		default:
			if cur == nil {
				continue
			}
			if fc, ok := parseNumstat(line); ok {
				cur.Files = append(cur.Files, fc)
			}
		}
	}
	if cur != nil {
		commits = append(commits, *cur)
	}
	if err := sc.Err(); err != nil {
		cmd.Wait()
		return nil, err
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("git log failed: %w", err)
	}

	// oldest first
	for i, j := 0, len(commits)-1; i < j; i, j = i+1, j-1 {
		commits[i], commits[j] = commits[j], commits[i]
	}
	progress("parse", fmt.Sprintf("%d commits parsed", len(commits)))
	return commits, nil
}

// parseNumstat handles the three numstat shapes:
//
//	12      3       path/to/file.go
//	-       -       binary/asset.png
//	5       1       src/{old => new}/file.go        (rename, brace form)
//	7       0       old.go => new.go                (rename, arrow form)
func parseNumstat(line string) (FileChange, bool) {
	parts := strings.SplitN(line, "\t", 3)
	if len(parts) != 3 {
		return FileChange{}, false
	}
	fc := FileChange{}
	if parts[0] == "-" || parts[1] == "-" {
		fc.Binary = true
	} else {
		fc.Adds, _ = strconv.Atoi(parts[0])
		fc.Dels, _ = strconv.Atoi(parts[1])
	}
	raw := parts[2]

	if i := strings.Index(raw, "{"); i >= 0 && strings.Contains(raw, " => ") && strings.Contains(raw, "}") {
		// brace rename: prefix{old => new}suffix
		j := strings.Index(raw, "}")
		inner := raw[i+1 : j]
		halves := strings.SplitN(inner, " => ", 2)
		if len(halves) == 2 {
			prefix, suffix := raw[:i], raw[j+1:]
			fc.OldPath = cleanPath(prefix + halves[0] + suffix)
			fc.Path = cleanPath(prefix + halves[1] + suffix)
			return fc, true
		}
	}
	if strings.Contains(raw, " => ") {
		halves := strings.SplitN(raw, " => ", 2)
		fc.OldPath = cleanPath(halves[0])
		fc.Path = cleanPath(halves[1])
		return fc, true
	}
	fc.Path = cleanPath(raw)
	return fc, fc.Path != ""
}

// cleanPath collapses the doubled separators brace-expansion can leave
// behind (e.g. "src//file.go") and trims quotes git adds for unicode paths.
func cleanPath(p string) string {
	p = strings.Trim(p, `"`)
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	return strings.TrimPrefix(filepath.ToSlash(p), "./")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

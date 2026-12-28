package revisions

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/gosource"
)

func repository(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY"} {
		if _, set := os.LookupEnv(key); set {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	runGit(t, "init", "-q")
	write(t, "go.mod", "module example.org/gates\n\ngo 1.22\n")
}

func runGit(t *testing.T, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "user.name=Test", "-c", "user.email=t@example.org"}, args...)
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", args, err, out)
	}
	return string(out)
}

func saveCommit(t *testing.T) {
	t.Helper()
	runGit(t, "add", "-A")
	runGit(t, "commit", "-qm", "revision")
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T, base, head, target string) *Snapshot {
	t.Helper()
	s, err := Open(base, head, target, gosource.Select)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestCommittedSnapshotsAndAffectedCallers(t *testing.T) {
	repository(t)
	const path = "gates/private/helper.go"
	const first = "package private\nfunc helper(b bool) bool { return b }\n"
	const second = "package private\nfunc helper(b bool) bool { return !b }\n"
	write(t, path, first)
	write(t, ".gitattributes", path+" export-ignore\n")
	write(t, "gates/private/public.go", `package private
func Gate(b bool) bool { return middle(b) }
func middle(b bool) bool { f := helper; return f(b) }
func unrelated(b bool) bool { helper := !b; return helper }
`)
	write(t, "other.go", "package other\nfunc untouched() bool { return false }\n")
	saveCommit(t)
	write(t, path, second)
	write(t, "other.go", "package other\nfunc untouched() bool { return true }\n")
	saveCommit(t)
	write(t, path, "dirty worktree: not valid Go")
	s := open(t, "HEAD~1", "HEAD", "gates")
	dir := filepath.FromSlash("gates/private")
	want := []Change{{dir, "Gate", ""}, {dir, "helper", ""}, {dir, "middle", ""}}
	if !slices.Equal(s.Changes, want) {
		t.Fatalf("changes: %+v, want %+v", s.Changes, want)
	}
	for root, want := range map[string]string{s.Before: first, s.After: second} {
		got, err := os.ReadFile(filepath.Join(root, path))
		if !filepath.IsAbs(root) || err != nil || string(got) != want {
			t.Fatalf("snapshot %q: %q, %v", root, got, err)
		}
	}
	s.Close()
	for _, root := range []string{s.Before, s.After} {
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Fatalf("snapshot still present: %s (%v)", root, err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "dirty worktree: not valid Go" {
		t.Fatalf("working tree was modified: %q (%v)", got, err)
	}
}

func TestWorkingTreeIncludesUntrackedAndDeletedFunctions(t *testing.T) {
	repository(t)
	write(t, ".gitignore", "ignored.go\n")
	write(t, "gate.go", "package gates\nfunc Gate() bool { return false }\n")
	write(t, "removed.go", "package gates\nfunc Removed() bool { return true }\n")
	saveCommit(t)
	const staged = "package gates\nfunc Staged() bool { return true }\n"
	write(t, "gate.go", staged)
	runGit(t, "add", "gate.go")
	write(t, "gate.go", "package gates\nfunc Gate() bool { return true }\n")
	if err := os.Remove("removed.go"); err != nil {
		t.Fatal(err)
	}
	write(t, "new.go", "package gates\nfunc Added() bool { return false }\n")
	write(t, "sub/only.go", "package sub\nfunc New() {}\n")
	for _, name := range []string{"ignored.go", "gate_test.go", "vendor/broken.go"} {
		write(t, name, "not Go")
	}
	s := open(t, "HEAD", "", "./...")
	want := []Change{{".", "Added", "added function"}, {".", "Gate", ""}, {".", "Removed", "deleted function"}, {"sub", "New", "added function"}}
	if !slices.Equal(s.Changes, want) {
		t.Fatalf("changes: %+v, want %+v", s.Changes, want)
	}
	if got := runGit(t, "show", ":gate.go"); got != staged {
		t.Fatalf("index was modified: %q", got)
	}
	if got := open(t, "HEAD", "", ".").Changes; !slices.Equal(got, want[:3]) {
		t.Fatalf("package target: %+v", got)
	}
}

func TestUnsupportedChangesDoNotDisappear(t *testing.T) {
	repository(t)
	const source = `package gates
const enabled = true
type Gate struct{}
func (Gate) Open() bool { return false }
func Decide() bool { return enabled }
func Other(b bool) bool { return b }
`
	write(t, "gate.go", source)
	saveCommit(t)
	write(t, "gate.go", strings.NewReplacer("enabled = true", "enabled = false", "return false", "return true", "Other(b bool) bool", "Other(b int) int").Replace(source))
	write(t, "inactive.go", "//go:build ignore\n\npackage gates\nfunc Missing() {}\n")
	s := open(t, "HEAD", "", ".")
	want := []Change{
		{".", "Decide", ""},
		{".", "Gate.Open", "unsupported method change"},
		{".", "Other", "changed function signature"},
		{".", "enabled", "unsupported const change"},
		{".", "inactive.go", "not selected by the current Go build"},
	}
	if !slices.Equal(s.Changes, want) {
		t.Fatalf("changes: %+v, want %+v", s.Changes, want)
	}
}

func TestImportOnlyChangeCannotPass(t *testing.T) {
	repository(t)
	const source = `package gates
import p "path"
func Base(s string) string { return p.Base(s) }
`
	write(t, "gate.go", source)
	saveCommit(t)
	write(t, "gate.go", strings.Replace(source, `"path"`, `"path/filepath"`, 1))
	changes := open(t, "HEAD", "", ".").Changes
	if len(changes) != 1 || changes[0].Name != "gate.go" || !strings.Contains(changes[0].Reason, "imports") {
		t.Fatalf("expected unsupported import change: %+v", changes)
	}
}

func TestUnsafeSourcesAreNotFollowed(t *testing.T) {
	repository(t)
	write(t, "gate/gate.go", "package gate\nfunc Decide() bool { return true }\n")
	saveCommit(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "gate.go"), "package gate\nfunc Decide() bool { return false }\n")
	if err := os.Rename("gate", "old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, "gate"); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if s, err := Open("HEAD", "", "gate/...", gosource.Select); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked ancestor: %v, %v", s, err)
	}
	if err := os.Symlink(filepath.Join(outside, "gate.go"), "linked.go"); err != nil {
		t.Fatal(err)
	}
	saveCommit(t)
	if s, err := Open("HEAD~1", "HEAD", ".", gosource.Select); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("committed symlink: %v, %v", s, err)
	}
	if s, err := Open("HEAD", "", "../outside", gosource.Select); err == nil {
		t.Fatalf("accepted escaping target: %+v", s)
	}
	if s, err := Open("--help", "HEAD", ".", gosource.Select); err == nil {
		t.Fatalf("accepted option as revision: %+v", s)
	}
}

// Package revisions inventories changes to the active, non-test Go build in
// isolated snapshots. It never checks out a revision or runs a Git filter.
package revisions

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/reoring/go4t/internal/gosource"
)

// Change identifies a package-level function, or an unsupported declaration
// or file. Dir is relative to the repository root. Only an empty Reason is
// eligible for comparison; it is not a verdict about the function.
type Change struct {
	Dir, Name, Reason string
}

// Snapshot holds absolute source roots until Close is called.
type Snapshot struct {
	Before, After string
	Changes       []Change
	root          string
}

func (s *Snapshot) Close() {
	if s.root != "" {
		os.RemoveAll(s.root)
		s.root = ""
	}
}

// Package selection is shared with comparison. Inventory still needs its
// own syntax with parser-level object resolution to identify affected users.
type selectPackage func(string) (gosource.Package, error)

// Open compares two commits, or base and the current files (including
// untracked, non-ignored files) when head is empty. A dot selects the current
// package; ./... and relative subtrees select packages recursively.
func Open(base, head, target string, selectGo selectPackage) (*Snapshot, error) {
	if base == "" {
		return nil, errors.New("expected a base revision")
	}
	if !filepath.IsLocal(target) {
		return nil, fmt.Errorf("expected a relative package or subtree, got %q", target)
	}
	out, err := gitOutput("", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	repo := filepath.Clean(strings.TrimSuffix(string(out), "\n"))
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(repo, cwd)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("working directory is not inside %s", repo)
	}
	target = filepath.Clean(target)
	dir := filepath.Join(rel, target)
	if filepath.Base(dir) == "..." {
		dir = filepath.Dir(dir)
	}
	include := scope{dir, target != "."}
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, err
	}
	tmp, err = filepath.EvalSymlinks(tmp)
	if err != nil {
		return nil, err
	}
	if p, err := filepath.Rel(repo, tmp); err == nil && filepath.IsLocal(p) {
		return nil, errors.New("temporary directory must be outside the Git checkout")
	}
	root, err := os.MkdirTemp(tmp, "go4t-revisions-")
	if err != nil {
		return nil, err
	}
	s := &Snapshot{Before: filepath.Join(root, "before"), After: filepath.Join(root, "after"), root: root}
	before, err := snapshot(repo, base, s.Before, include)
	if err != nil {
		s.Close()
		return nil, err
	}
	after, err := snapshot(repo, head, s.After, include)
	if err != nil {
		s.Close()
		return nil, err
	}
	s.Changes, err = inventory(s.Before, s.After, before, after, selectGo)
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

type scope struct {
	dir       string
	recursive bool
}

func (s scope) includes(name string) bool {
	dir := filepath.Dir(name)
	for _, part := range strings.Split(filepath.ToSlash(dir), "/") {
		if part == "vendor" || part == ".git" {
			return false
		}
	}
	if dir != s.dir && !(s.recursive && below(s.dir, dir)) {
		// A parent module governs selection even for a narrow subtree.
		return moduleFile(name) && below(dir, s.dir)
	}
	if moduleFile(name) {
		return true
	}
	switch filepath.Ext(name) {
	case ".go":
		return !strings.HasSuffix(name, "_test.go")
	case ".s", ".S", ".sx", ".syso", ".c", ".C", ".h", ".hh", ".hpp", ".hxx", ".cc", ".cpp", ".cxx", ".m", ".f", ".F", ".for", ".f90", ".swig", ".swigcxx":
		return true
	}
	return false
}

func below(parent, child string) bool {
	return parent == "." || strings.HasPrefix(child, parent+string(filepath.Separator))
}

func moduleFile(name string) bool {
	switch filepath.Base(name) {
	case "go.mod", "go.sum", "go.work", "go.work.sum":
		return true
	}
	return false
}

func git(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"--no-pager", "--no-replace-objects", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

func gitOutput(dir string, args ...string) ([]byte, error) {
	out, err := git(dir, args...).Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(exit.Stderr))
	}
	return out, err
}

type files map[string][sha256.Size]byte

type writer struct {
	files files
	dest  string
	buf   [32 * 1024]byte
}

func snapshot(repo, ref, dest string, include scope) (files, error) {
	if err := os.Mkdir(dest, 0o700); err != nil {
		return nil, err
	}
	var listing []byte
	var err error
	if ref == "" {
		listing, err = gitOutput(repo, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--deduplicate")
	} else {
		id, e := gitOutput(repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
		if e != nil {
			return nil, fmt.Errorf("resolve %q: %w", ref, e)
		}
		listing, err = gitOutput(repo, "ls-tree", "-rz", "--full-tree", strings.TrimSpace(string(id)))
	}
	if err != nil {
		return nil, err
	}
	result := writer{files: make(files), dest: dest}
	var names []string
	var ids bytes.Buffer
	for len(listing) > 0 {
		var entry, meta []byte
		entry, listing, _ = bytes.Cut(listing, []byte{0})
		if ref != "" {
			meta, entry, _ = bytes.Cut(entry, []byte{'\t'})
		}
		name := filepath.FromSlash(string(entry))
		if !include.includes(name) {
			continue
		}
		if !filepath.IsLocal(name) || name != filepath.Clean(name) {
			return nil, fmt.Errorf("unsafe Git path %q", name)
		}
		if ref == "" {
			if err := result.copyWorking(repo, name); err != nil {
				return nil, err
			}
			continue
		}
		fields := bytes.Fields(meta)
		if len(fields) != 3 || !bytes.HasPrefix(fields[0], []byte("100")) {
			return nil, fmt.Errorf("%s: expected a regular Git file, not a symlink or submodule", name)
		}
		ids.Write(fields[2])
		ids.WriteByte('\n')
		names = append(names, name)
	}
	if len(names) != 0 {
		if err := result.copyBlobs(repo, names, &ids); err != nil {
			return nil, err
		}
	}
	return result.files, nil
}

// Read raw blobs, not git archive (export-ignore and export-subst can silently
// drop or rewrite source) or a checkout (which can run filters and hooks).
func (w *writer) copyBlobs(repo string, names []string, ids io.Reader) error {
	cmd := git(repo, "cat-file", "--batch=%(objectsize)")
	cmd.Stdin = ids
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReader(pipe)
	for _, name := range names {
		var header string
		header, err = r.ReadString('\n')
		if err != nil {
			break
		}
		var size int64
		size, err = strconv.ParseInt(strings.TrimSuffix(header, "\n"), 10, 64)
		if err != nil || size < 0 {
			err = fmt.Errorf("%s: invalid Git blob header %q", name, header)
			break
		}
		if err = w.save(name, r, size); err != nil {
			break
		}
		if sep, e := r.ReadByte(); e != nil || sep != '\n' {
			err = fmt.Errorf("%s: incomplete Git blob", name)
			break
		}
	}
	pipe.Close()
	if err = errors.Join(err, cmd.Wait()); err != nil {
		return fmt.Errorf("git cat-file: %w", err)
	}
	return nil
}

func (w *writer) copyWorking(repo, name string) error {
	// ls-files can still include index entries below a directory that was
	// removed or replaced by a symlink. Check every component, not just the leaf.
	path := repo
	var info os.FileInfo
	var err error
	for _, part := range strings.Split(name, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err = os.Lstat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: refusing to follow symlink %s", name, path)
		}
	}
	if info.IsDir() {
		return nil // tracked file replaced by a directory
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: expected a regular file", name)
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	actual, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, actual) {
		return fmt.Errorf("%s: file replaced during snapshot", name)
	}
	if err := w.save(name, in, actual.Size()); err != nil {
		return err
	}
	end, err := in.Stat()
	if err != nil {
		return err
	}
	if end.Size() != actual.Size() || !end.ModTime().Equal(actual.ModTime()) {
		return fmt.Errorf("%s: file changed during snapshot", name)
	}
	return nil
}

func (w *writer) save(name string, src io.Reader, size int64) (err error) {
	h := sha256.New()
	var dst io.Writer = h
	// Do not activate a workspace that may point outside the snapshot.
	if filepath.Base(name) != "go.work" && filepath.Base(name) != "go.work.sum" {
		path := filepath.Join(w.dest, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		out, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if openErr != nil {
			return openErr
		}
		defer func() { err = errors.Join(err, out.Close()) }()
		dst = io.MultiWriter(out, h)
	}
	n, err := io.CopyBuffer(dst, io.LimitReader(src, size), w.buf[:])
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: %w", name, io.ErrUnexpectedEOF)
	}
	w.files[name] = [sha256.Size]byte(h.Sum(nil))
	return nil
}

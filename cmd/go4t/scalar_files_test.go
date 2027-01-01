package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/scalarbundle"
)

func scalarDiskSample(tag string) scalarbundle.Files {
	return scalarbundle.Files{
		Source:   []byte("source " + tag),
		IR:       []byte("ir " + tag),
		Spec:     []byte("spec " + tag),
		Evidence: []byte("evidence " + tag),
		Report:   []byte("report " + tag),
	}
}

func checkScalarDirectory(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(names) {
		t.Fatalf("%s: want only %v, got %v (%v)", dir, names, entries, err)
	}
	for i, name := range names {
		if entries[i].Name() != name {
			t.Fatalf("%s: want %q, got %q", dir, name, entries[i].Name())
		}
	}
}

func TestScalarFilesConcurrentPublication(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "bundle")
	proposals := []scalarbundle.Files{scalarDiskSample("one"), scalarDiskSample("two")}
	proposals[1].Spec = nil
	type result struct {
		i   int
		err error
	}
	staged := make(chan struct{}, 2)
	release := make(chan struct{})
	done := make(chan result, 2)
	for i, files := range proposals {
		go func() {
			err := publishScalarFiles(dir, "pick", files, func() error {
				staged <- struct{}{}
				<-release
				return nil
			})
			done <- result{i, err}
		}()
	}
	for range proposals {
		select {
		case <-staged:
		case r := <-done:
			close(release)
			<-done
			t.Fatalf("publisher %d returned before recheck: %v", r.i, r.err)
		}
	}
	_, before := os.Lstat(dir)
	close(release)
	a, b := <-done, <-done
	if !os.IsNotExist(before) || (a.err == nil) == (b.err == nil) {
		t.Fatalf("expected no early output and one winner: before=%v, results=%v, %v", before, a.err, b.err)
	}
	if a.err != nil {
		a = b
	}
	got, err := readScalarFiles(dir, "pick")
	if err != nil || !reflect.DeepEqual(got, proposals[a.i]) {
		t.Fatalf("incomplete or mixed winner: %+v (%v)", got, err)
	}
	checkScalarDirectory(t, parent, "bundle")
}

func TestScalarFilesRecheckFailure(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "bundle")
	files := scalarDiskSample("original")
	files.Spec = nil
	changed := errors.New("input changed")
	err := publishScalarFiles(dir, "pick", files, func() error {
		entries, err := os.ReadDir(parent)
		if err != nil || len(entries) != 1 || entries[0].Name() == "bundle" {
			t.Fatalf("expected only a private stage: %v (%v)", entries, err)
		}
		got, err := readScalarFiles(filepath.Join(parent, entries[0].Name()), "pick")
		if err != nil || !reflect.DeepEqual(got, files) {
			t.Fatalf("rechecked before staging the complete tree: %+v (%v)", got, err)
		}
		return changed
	})
	if !errors.Is(err, changed) {
		t.Fatalf("lost input recheck failure: %v", err)
	}
	checkScalarDirectory(t, parent)
}

func TestScalarFilesDestinationConflict(t *testing.T) {
	for _, kind := range []string{"empty directory", "dangling symlink", "directory created during recheck"} {
		t.Run(kind, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "bundle")
			var original os.FileInfo
			create := func() error {
				var err error
				if kind == "dangling symlink" {
					err = os.Symlink("missing", dir)
				} else {
					err = os.Mkdir(dir, 0o700)
				}
				if err != nil {
					t.Fatal(err)
				}
				original, err = os.Lstat(dir)
				if err != nil {
					t.Fatal(err)
				}
				return nil
			}
			var recheck func() error
			if kind == "directory created during recheck" {
				recheck = create
			} else {
				create()
			}
			if err := publishScalarFiles(dir, "pick", scalarDiskSample("new"), recheck); err == nil {
				t.Fatal("published over a conflicting destination")
			}
			after, err := os.Lstat(dir)
			if err != nil || !os.SameFile(original, after) {
				t.Fatalf("replaced destination: %v", err)
			}
			if after.IsDir() {
				checkScalarDirectory(t, dir)
			}
			checkScalarDirectory(t, parent, "bundle")
		})
	}
}

func TestScalarFilesRejectIncompletePublication(t *testing.T) {
	parent := t.TempDir()
	for _, part := range []string{"source", "spec"} {
		files := scalarDiskSample("invalid")
		if part == "source" {
			files.Source = nil
		} else {
			files.Spec = []byte{}
		}
		if err := publishScalarFiles(filepath.Join(parent, part), "pick", files, nil); err == nil {
			t.Fatalf("published empty %s", part)
		}
	}
	checkScalarDirectory(t, parent)
}

func TestScalarFilesReadOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "source"), 0o700); err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, filepath.Join(dir, "source", "pick.gt"), "source saved")
	toolsWrite(t, filepath.Join(dir, "pick.ir.json"), "ir saved")
	toolsWrite(t, filepath.Join(dir, "derived.spec.gt"), "spec saved")
	toolsWrite(t, filepath.Join(dir, "evidence.smt2"), "evidence saved")
	report := toolsWrite(t, filepath.Join(dir, "report.json"), "report saved")
	stamp := time.Unix(1234567890, 0)
	if err := os.Chtimes(report, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	got, err := readScalarFiles(dir, "pick")
	if err != nil || !reflect.DeepEqual(got, scalarDiskSample("saved")) {
		t.Fatalf("unexpected snapshot: %+v (%v)", got, err)
	}
	info, err := os.Stat(report)
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("report rewritten: %v (%v)", info, err)
	}
	if _, err := readScalarFiles(dir, "other"); err == nil {
		t.Fatal("ignored the original target")
	}
}

func TestScalarFilesMalformedTree(t *testing.T) {
	for _, kind := range []string{"missing", "case alias", "extra", "nested extra", "empty spec", "oversize", "directory", "hard link", "file symlink", "source symlink", "root symlink"} {
		t.Run(kind, func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			parent := t.TempDir()
			dir := filepath.Join(parent, "bundle")
			must(publishScalarFiles(dir, "pick", scalarDiskSample("saved"), nil))
			report := filepath.Join(dir, scalarbundle.ReportFile)
			source := filepath.Join(dir, scalarbundle.SourceDir)
			switch kind {
			case "missing":
				must(os.Remove(report))
			case "case alias":
				must(os.Rename(report, filepath.Join(dir, "Report.json")))
			case "extra":
				toolsWrite(t, filepath.Join(dir, ".hidden"), "extra")
			case "nested extra":
				must(os.Mkdir(filepath.Join(source, "nested"), 0o700))
			case "empty spec":
				must(os.Truncate(filepath.Join(dir, scalarbundle.SpecFile), 0))
			case "oversize":
				must(os.Truncate(report, scalarbundle.MaxFileSize+1))
			case "directory":
				must(os.Remove(report))
				must(os.Mkdir(report, 0o700))
			case "hard link":
				must(os.Remove(report))
				must(os.Link(filepath.Join(dir, scalarbundle.SourceFile("pick")), report))
			case "file symlink", "source symlink", "root symlink":
				link := map[string]string{"file symlink": report, "source symlink": source, "root symlink": dir}[kind]
				outside := filepath.Join(parent, "outside")
				must(os.Rename(link, outside))
				must(os.Symlink(outside, link))
			}
			if _, err := readScalarFiles(dir+string(filepath.Separator), "pick"); err == nil {
				t.Fatal("accepted malformed bundle")
			}
		})
	}
}

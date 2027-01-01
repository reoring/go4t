package main

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/scalarbundle"
)

// Only the original typed target supplies a variable path component. The
// report, source and solver evidence are all opaque bytes at this boundary.
func scalarLayout(name string, files *scalarbundle.Files) (map[string]*[]byte, error) {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, `./\:`) {
		return nil, fmt.Errorf("synth: invalid scalar bundle target %q", name)
	}
	return map[string]*[]byte{
		scalarbundle.SourceFile(name): &files.Source,
		scalarbundle.IRFile(name):     &files.IR,
		scalarbundle.SpecFile:         &files.Spec,
		scalarbundle.EvidenceFile:     &files.Evidence,
		scalarbundle.ReportFile:       &files.Report,
	}, nil
}

func publishScalarFiles(dir, name string, files scalarbundle.Files, recheck func() error) error {
	parts, err := scalarLayout(name, &files)
	if err != nil {
		return err
	}
	if files.Spec == nil {
		delete(parts, scalarbundle.SpecFile)
	}
	for rel, data := range parts {
		if len(*data) == 0 || len(*data) > scalarbundle.MaxFileSize {
			return fmt.Errorf("synth: invalid scalar bundle file size for %q", rel)
		}
	}
	// stageReview rechecks the input and destination before the rename. Two
	// publishers cannot rename over each other: the winner is never empty.
	return stageReview("synth", dir, func(staging string) error {
		if err := os.Mkdir(filepath.Join(staging, scalarbundle.SourceDir), 0o700); err != nil {
			return err
		}
		for rel, data := range parts {
			if err := driver.WriteNew(filepath.Join(staging, rel), *data); err != nil {
				return err
			}
		}
		return nil
	}, recheck)
}

func readScalarFiles(dir, name string) (scalarbundle.Files, error) {
	var files scalarbundle.Files
	remaining, err := scalarLayout(name, &files)
	if err != nil {
		return scalarbundle.Files{}, err
	}
	dir = filepath.Clean(dir)
	seen := make([]os.FileInfo, 0, len(remaining))
	for _, sub := range []string{"", scalarbundle.SourceDir} {
		entries, err := scalarEntries(filepath.Join(dir, sub), len(remaining))
		if err != nil {
			return scalarbundle.Files{}, err
		}
		for _, info := range entries {
			rel := path.Join(sub, info.Name())
			if rel == scalarbundle.SourceDir && info.IsDir() {
				continue
			}
			dst := remaining[rel]
			if dst == nil {
				return scalarbundle.Files{}, fmt.Errorf("synth: unexpected scalar bundle entry %q", rel)
			}
			delete(remaining, rel)
			for _, other := range seen {
				if os.SameFile(info, other) {
					return scalarbundle.Files{}, fmt.Errorf("synth: aliased scalar bundle file %q", rel)
				}
			}
			seen = append(seen, info)
			*dst, err = readScalarFile(filepath.Join(dir, rel), info)
			if err != nil {
				return scalarbundle.Files{}, err
			}
		}
	}
	delete(remaining, scalarbundle.SpecFile)
	for rel := range remaining {
		return scalarbundle.Files{}, fmt.Errorf("synth: missing scalar bundle file %q", rel)
	}
	return files, nil
}

// The root has one directory in place of the source file. Neither level
// needs more entries than the number of remaining artifacts.
func scalarEntries(dir string, limit int) ([]os.FileInfo, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("synth: expected a scalar bundle directory: %s", dir)
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.Readdir(limit + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > limit {
		return nil, fmt.Errorf("synth: extra scalar bundle entries in %s", dir)
	}
	return entries, nil
}

func readScalarFile(filename string, info os.FileInfo) ([]byte, error) {
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > scalarbundle.MaxFileSize {
		return nil, fmt.Errorf("synth: invalid scalar bundle file %q", filename)
	}
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, fmt.Errorf("%s: %w", filename, err)
	}
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, actual) || info.Size() != actual.Size() || !info.ModTime().Equal(actual.ModTime()) {
		return nil, fmt.Errorf("synth: scalar bundle file changed while reading %q", filename)
	}
	return data, nil
}

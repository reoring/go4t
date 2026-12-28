package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/gosource"
	"github.com/reoring/go4t/parser"
)

type treeRun struct {
	call      []string // original command and flags, replacing only the pattern
	target    int
	fullTypes bool
	recursive bool
	session   extract.Session
	checked   int
	failed    bool
}

func runTree(command string, args []string) error {
	if command != "analyze" && command != "check" && command != "explore" {
		return errors.New(usage)
	}
	t := treeRun{call: append([]string{command}, args...), target: -1}
	for i, arg := range args {
		pattern := arg == "..." || strings.HasSuffix(filepath.ToSlash(arg), "/...")
		if pattern || command == "analyze" {
			if t.target != -1 || arg == "" || strings.HasPrefix(arg, "-") {
				return errors.New(usage)
			}
			t.target, t.recursive = i+1, pattern
		} else if command == "check" {
			if arg != "--full-types" {
				return errors.New(usage)
			}
			t.fullTypes = true
		}
	}
	if t.target < 0 || command == "explore" && t.target != 1 && t.target != len(args) {
		return errors.New(usage)
	}
	root := t.call[t.target]
	if t.recursive {
		root = filepath.Dir(root)
		if filepath.Base(root) == "..." {
			return errors.New(usage)
		}
	}
	t.walk(root, true)
	if t.failed {
		return exitStatus(1)
	}
	if t.checked == 0 {
		switch command {
		case "analyze":
			return fmt.Errorf("analyze: no extractable Go functions in %s", root)
		case "check":
			return fmt.Errorf("check: no .gt packages or %s functions in %s", gosource.VerifyDirective, root)
		default:
			return fmt.Errorf("explore: no packages with initial and step functions in %s", root)
		}
	}
	return nil
}

// Keep checking independent packages. A child returning exitStatus has already
// printed its diagnostic or JSON report; don't turn it into a second error.
func (t *treeRun) fail(err error) {
	t.failed = true
	var status exitStatus
	if !errors.As(err, &status) {
		fmt.Fprintln(os.Stderr, err)
	}
}

func (t *treeRun) walk(dir string, root bool) {
	entries, err := os.ReadDir(dir) // lexical order for both files and subtrees
	if err != nil {
		t.fail(err)
		return
	}
	if !root && slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return e.Name() == "go.mod" || e.Name() == "go4t.mod"
	}) {
		fmt.Fprintf(os.Stderr, "SKIP %s: nested module\n", dir)
		return
	}
	command := t.call[0]
	if command != "explore" {
		if err := t.goPackage(dir, entries); errors.Is(err, gosource.ErrNoFiles) {
			fmt.Fprintf(os.Stderr, "SKIP %v\n", err)
		} else if err != nil {
			if command == "analyze" {
				fmt.Fprintf(os.Stdout, "UNSUPPORTED %s: %v\n", dir, err)
			} else {
				t.fail(err)
			}
		}
	}
	if command != "analyze" {
		ok, err := treeGT(dir, entries, command == "explore")
		if err != nil {
			t.fail(err)
		} else if ok {
			t.call[t.target] = dir
			if strings.HasPrefix(dir, "-") {
				t.call[t.target] = "./" + dir
			}
			if command == "explore" {
				// Leave stdout as a stream of unmodified verification reports.
				fmt.Fprintf(os.Stderr, "explore %s\n", dir)
				err = run(t.call)
			} else {
				err = checkDirectWithSession([]string{t.call[t.target]}, t.fullTypes, &t.session)
			}
			if err != nil {
				t.fail(err)
			} else {
				t.checked++
			}
		}
	}
	if !t.recursive {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		child := filepath.Join(dir, name)
		if name == "vendor" || name == "testdata" || strings.HasSuffix(name, "_gen") {
			fmt.Fprintf(os.Stderr, "SKIP %s: excluded directory\n", child)
			continue
		}
		t.walk(child, false)
	}
}

func (t *treeRun) goPackage(dir string, entries []os.DirEntry) error {
	analyze := t.call[0] == "analyze"
	session := &t.session
	if analyze {
		// Unlike check, analyze has no sidecars that can revisit a package.
		// Release its type graph before descending into the next directory.
		session = new(extract.Session)
	}
	var names []string
	var err error
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name[0] == '.' || name[0] == '_' {
			continue
		}
		if !analyze {
			// Don't invoke go list on every unmarked package. Only the active
			// AST, never this cheap prefilter, can select a declaration.
			data, readErr := os.ReadFile(filepath.Join(dir, name))
			if readErr != nil {
				return readErr
			}
			if !bytes.Contains(data, []byte(gosource.VerifyDirective)) {
				continue
			}
		}
		names, err = session.Roots(dir, !analyze)
		break
	}
	if err != nil || len(names) == 0 {
		return err
	}
	// Share types, not extraction results: one unsupported function must
	// not hide its pure siblings. Keep single-root load errors attributed.
	pkg, loadErr := session.Load(dir)
	if loadErr != nil && len(names) > 1 {
		return loadErr
	}
	for _, name := range names {
		var src []byte
		var err error
		if loadErr != nil {
			err = fmt.Errorf("extract %s: %w", name, loadErr)
		} else {
			src, err = pkg.Function(name)
		}
		if err == nil {
			err = checkExtraction(src, t.fullTypes)
		}
		if err != nil {
			exclusion := fmt.Errorf("UNSUPPORTED %s:%s: %w", dir, name, err)
			if analyze {
				fmt.Fprintln(os.Stdout, exclusion)
			} else {
				t.fail(exclusion)
			}
			continue
		}
		t.checked++
		if analyze {
			fmt.Fprintf(os.Stdout, "EXTRACTABLE %s:%s\n", dir, name)
		} else {
			fmt.Fprintf(os.Stderr, "EXTRACTED %s:%s (not a proof)\n", dir, name)
		}
	}
	return nil
}

// Only handwritten entry files select a package. The ordinary command still
// loads the whole package, including any generated bindings it depends on.
func treeGT(dir string, entries []os.DirEntry, explore bool) (bool, error) {
	var initial, step, source bool
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".gt") {
			continue
		}
		name := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(name)
		if err != nil {
			return false, err
		}
		header, _, _ := bytes.Cut(data, []byte("\n"))
		if bytes.HasPrefix(header, []byte("// Code generated ")) && bytes.HasSuffix(bytes.TrimSpace(header), []byte(" DO NOT EDIT.")) {
			continue
		}
		if !explore {
			return true, nil
		}
		source = true
		file, err := parser.Parse(string(data))
		if err != nil {
			return false, diagnostic(name, err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				initial = initial || fn.Name == "initial"
				step = step || fn.Name == "step"
			}
		}
		if initial && step {
			return true, nil
		}
	}
	if source {
		fmt.Fprintf(os.Stderr, "SKIP %s: missing initial or step function\n", dir)
	}
	return false, nil
}

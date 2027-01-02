package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/machinesynth"
)

const revisionOpen = `package demo
type State = Off | On deriving Eq
type Event = Toggle deriving Eq
func initial() State { Off }
func goal(s State) Bool { s == On }
func receipt(p Bool, s State, e Event, n State) Bool { false }
func safe(p Bool, s State, e Event, n State) Bool { true }
func retain(s State, n State) Bool { true }
`
const revisionConflict = revisionOpen + "//go4t:transition Off Toggle Off\n"
const revisionUnique = revisionOpen + "//go4t:transition On Toggle Off\n"

func TestIncrementalOptions(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.gt")
	for _, flags := range [][]string{
		{"--incremental"}, {"--incremental=false", missing}, {"--incremental=false", "--incremental", missing},
		{missing, "--incremental", "other.gt"}, {"--incremental", missing, "--json"},
		{"--incremental", "-", missing}, {"--incremental", missing, "-"}, {"--incremental", "-", "-"},
		{"--incremental", "-o=", missing}, {"--incremental", "--interactive", missing},
		{"--interactive=false", "--incremental", missing}, {"--incremental", "--answer", "On,Toggle=Off", missing},
		{"--incremental", "--plan", "auto", missing}, {"--incremental", "--bundle", "new", missing},
		{"--incremental", "--check-bundle", "old", missing}, {"--incremental", "--depth=0", missing},
		{"--incremental", "--against=", missing}, {"--incremental", "--emit-go=", missing},
		{"--incremental", "--domain=", missing}, {"--incremental", "--func=", missing},
		{"--incremental", "--limit=1000000", missing}, {"--incremental", "--timeout=30s", missing},
		{"--incremental", "--contract", "contract.json", missing}, {"--incremental", "--receipt", "receipt.json", missing},
	} {
		if err := run(append([]string{"synth"}, flags...)); err == nil || !strings.Contains(err.Error(), "--incremental") {
			t.Errorf("%v: expected mode error before reading inputs, got %v", flags, err)
		}
	}
}

func TestIncrementalConflictAndRecovery(t *testing.T) {
	dir := t.TempDir()
	toolsWrite(t, filepath.Join(dir, "open.gt"), revisionOpen)
	toolsWrite(t, filepath.Join(dir, "conflict.gt"), revisionConflict)
	toolsWrite(t, filepath.Join(dir, "ok.gt"), revisionUnique)
	out, diag, code := toolsCommand(t, dir, "ignored.gt\n", "synth", "--incremental", "--json", "-o", "review", "open.gt", "conflict.gt", "ok.gt")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if code != 0 || diag != "" || len(lines) != 3 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("exit %d: %s %s", code, out, diag)
	}
	previous := ""
	for i, tc := range []struct {
		source, outcome, mode string
		solutions, rechecked  int
	}{
		{revisionOpen, "UNDERSPECIFIED", "FULL", 2, 4},
		{revisionConflict, "CONFLICT", "INCREMENTAL", 0, 0},
		{revisionUnique, "SYNTHESIZED", "INCREMENTAL", 1, 0},
	} {
		var r machinesynth.Revision
		if err := json.Unmarshal([]byte(lines[i]), &r); err != nil || r.Profile != "history-incremental" || r.Version != 1 || r.Outcome != tc.outcome || r.InputSHA256 != abstractSHA([]byte(tc.source)) || r.PreviousSHA256 != previous {
			t.Fatalf("revision %d: %s (%v)", i, lines[i], err)
		}
		if r.Search != (machinesynth.Counts{Tables: 4, ReachPass: 2, Solutions: tc.solutions}) || r.Reuse.Mode != tc.mode || r.Reuse.Rechecked != tc.rechecked || r.Reuse.Reused != 4-tc.rechecked || r.Reuse.Reason == "" {
			t.Fatalf("wrong search accounting: %s", lines[i])
		}
		if (r.History != nil) != (i == 2) || (r.Question != nil) != (i == 0) || i == 0 && (r.Question.State != "On" || r.Question.Event != "Toggle" || r.Question.Candidates != 2) {
			t.Fatalf("wrong question or history: %s", lines[i])
		}
		previous = r.InputSHA256
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "review", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var ir machinesynth.FiniteIR
	if read("requirements.gt") != revisionUnique || read("report.json") != lines[2]+"\n" || json.Unmarshal([]byte(read("machine.ir.json")), &ir) != nil || !slices.Contains(ir.Rows, [3]string{"On", "Toggle", "Off"}) {
		t.Fatal("review does not describe the last revision")
	}
	if stdout, stderr, status := toolsCommand(t, dir, "", "check", "review/source/machine.gt"); status != 0 {
		t.Fatalf("invalid emitted machine: %d %s %s", status, stdout, stderr)
	}
	out, diag, code = toolsCommand(t, dir, "", "synth", "--incremental", "-o", "review", "ok.gt")
	if code == 0 || out != "" || !strings.Contains(diag, "refusing") || read("report.json") != lines[2]+"\n" {
		t.Fatalf("existing review: exit %d: %s %s", code, out, diag)
	}
}

func TestIncrementalUnfinishedInput(t *testing.T) {
	dir := t.TempDir()
	toolsWrite(t, filepath.Join(dir, "ok.gt"), revisionUnique)
	toolsWrite(t, filepath.Join(dir, "open.gt"), revisionOpen)
	toolsWrite(t, filepath.Join(dir, "conflict.gt"), revisionConflict)
	toolsWrite(t, filepath.Join(dir, "bad.gt"), "not a model")
	for _, tc := range []struct {
		stdin, outcome, diagnostic string
		lines                      int
	}{
		{"ok.gt\nopen.gt\n", "UNDERSPECIFIED", "", 2},
		{"ok.gt\nconflict.gt", "CONFLICT", "", 2},
		{"", "", "revision path", 0},
		{"ok.gt\n \t\nok.gt\n", "", "empty revision path", 1},
		{"ok.gt\nmissing.gt\n", "", "missing.gt", 1},
		{"ok.gt\nbad.gt\n", "", "bad.gt", 1},
	} {
		out, diag, code := toolsCommand(t, dir, tc.stdin, "synth", "--incremental", "--json", "-o", "new/review", "-")
		if code != 1 || strings.Count(out, "\n") != tc.lines || !strings.Contains(out, tc.outcome) || !strings.Contains(diag, tc.diagnostic) || tc.diagnostic == "" && diag != "" {
			t.Fatalf("input %q: exit %d: %s %s", tc.stdin, code, out, diag)
		}
		if _, err := os.Lstat(filepath.Join(dir, "new")); !os.IsNotExist(err) {
			t.Fatalf("premature publication for %q: %v", tc.stdin, err)
		}
	}
	out, diag, code := toolsCommand(t, dir, "ok.gt\n", "synth", "--incremental", "open.gt")
	if code != 1 || diag != "" || !strings.Contains(out, "UNDERSPECIFIED") || !strings.Contains(out, "solutions=2") || !strings.Contains(out, "rechecked=4") {
		t.Fatalf("non-prompting summary: exit %d: %s %s", code, out, diag)
	}
}

// Interpose an edit or interruption when the CLI asks for the next path.
type revisionBoundary func() error

func (f revisionBoundary) Read([]byte) (int, error) {
	if err := f(); err != nil {
		return 0, err
	}
	return 0, io.EOF
}

func TestIncrementalStreamBoundary(t *testing.T) {
	for _, scenario := range []string{"resubmit", "changed", "cancel", "read error"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			input := toolsWrite(t, filepath.Join(dir, "live.gt"), revisionUnique)
			dest := filepath.Join(dir, "review")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out bytes.Buffer
			edit := strings.Replace(revisionUnique, "On Toggle Off", "On Toggle On", 1)
			boundary := revisionBoundary(func() error {
				if !bytes.HasSuffix(out.Bytes(), []byte("\n")) || !bytes.Contains(out.Bytes(), []byte("SYNTHESIZED")) {
					return errors.New("no response before next path")
				}
				if _, err := os.Lstat(dest); !os.IsNotExist(err) {
					return errors.New("published before EOF")
				}
				switch scenario {
				case "read error":
					return io.ErrUnexpectedEOF
				case "cancel":
					cancel()
					return nil
				}
				return os.WriteFile(input, []byte(edit), 0o600)
			})
			tail := ""
			if scenario == "resubmit" {
				tail = input + "\n"
			}
			in := io.MultiReader(strings.NewReader(input+"\n"), boundary, strings.NewReader(tail))
			err := synthesizeRevisions(ctx, []string{"-"}, in, &out, dest, true)
			if scenario == "resubmit" {
				b, readErr := os.ReadFile(filepath.Join(dest, "report.json"))
				var last machinesynth.Revision
				if err != nil || readErr != nil || json.Unmarshal(b, &last) != nil || last.InputSHA256 != abstractSHA([]byte(edit)) || last.PreviousSHA256 != abstractSHA([]byte(revisionUnique)) || !bytes.HasSuffix(out.Bytes(), b) {
					t.Fatalf("resubmit: %s (%v, %v)", out.Bytes(), err, readErr)
				}
				return
			}
			if err == nil || scenario == "changed" && !strings.Contains(err.Error(), "changed during synthesis") || scenario == "cancel" && !errors.Is(err, context.Canceled) || scenario == "read error" && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("%s: %v", scenario, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "live.gt" {
				t.Fatalf("left a partial review: %v (%v)", entries, err)
			}
		})
	}
}

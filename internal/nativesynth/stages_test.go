package nativesynth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

const stageSource = `package selection
type Facts = { enabled: Bool }
synth func eligible(o Facts) Bool
law identity(o Facts) { eligible(o) == o.enabled }
`

const entrySource = `package entry
type Facts = { active: Bool, ready: Bool }
synth func allow(o Facts) Bool
rules allow(o Facts) {
  absent: !o.active => false
  blocked: !o.ready => false
  allowed: o.active && o.ready => true
}
`

func TestInvalidStageConnections(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const upstream = "//go4t:stage gate selection.gt\n"
	const link = "//go4t:from allow.active = gate.eligible\n"
	write("selection.gt", stageSource)
	write("nested.gt", stageSource+upstream)
	write("enum.gt", `package e
type Facts = { enabled: Bool }
type Answer = Always
synth func eligible(o Facts) Answer
law all(o Facts) { eligible(o) == Always }
`)
	for _, tc := range []struct{ source, reason string }{
		{upstream, "unused stage"},
		{link, "invalid stage connection"},
		{upstream + link + upstream, "distinct upstream"},
		{upstream + link + "//go4t:fact allow.active = true\n", "duplicate"},
		{upstream + link + "//go4t:from allow.ready = gate.eligible\n", "invalid stage connection"},
		{upstream + "//go4t:from gate.enabled = allow.allow\n", "invalid stage connection"},
		{upstream + "//go4t:from allow.ready = gate.typo\n", "invalid stage connection"},
		{"//go4t:stage gate ../escape.gt\n" + link, "invalid stage"},
		{"//go4t:stage gate rules.gt\n" + link, "distinct regular"},
		{"//go4t:stage gate nested.gt\n" + link, "upstream stages"},
		{"//go4t:stage gate enum.gt\n" + link, "must return Bool"},
		{"//go4t:fact missing.unknown = false\n", "unknown stage"},
		{"//go4t:yeld Fail = false\n", "unknown native directive"},
		{"//go4t:yield Missing = false\n", "unknown yield"},
		{"//go4t:fact allow.ready =\n", "malformed"},
	} {
		src := entrySource + tc.source
		_, err := new(Report).assemble(Request{Input: write("rules.gt", src), Source: []byte(src)})
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("%q: expected %s, got %v", tc.source, tc.reason, err)
		}
	}
}

func TestStageSymlinkOutsideEntry(t *testing.T) {
	dir := t.TempDir()
	outer := filepath.Join(t.TempDir(), "outside.gt")
	if err := os.WriteFile(outer, []byte(stageSource), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outer, filepath.Join(dir, "indirect.gt")); err != nil {
		t.Skip(err)
	}
	_, err := new(Report).assemble(Request{Input: filepath.Join(dir, "rules.gt"), Source: []byte(entrySource + "//go4t:stage gate indirect.gt\n//go4t:from allow.active = gate.eligible\n")})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatal(err)
	}
}

func TestNativeEvidenceRequiresCompleteProduct(t *testing.T) {
	for _, r := range []verify.Report{{Verdict: verify.Exhaustive, Checked: 7}, {Verdict: verify.Exhaustive, Checked: 9}, {Verdict: verify.Proved}, {Verdict: verify.Tested, Checked: 8}, {Verdict: verify.Bounded, Checked: 8}} {
		if complete(r, 8) == nil || failureVerdict(r).Success() {
			t.Fatalf("accepted incomplete evidence: %+v", r)
		}
	}
}

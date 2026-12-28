package recipe

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

const webBindingSource = `package storefront
//go4t:ready Status.Checks
//go4t:web-application-v1 example.org/apps/v1.Application example.org/data/v1.Database
//go4t:workload Spec.Image Spec.Config Spec.Replicas Spec.Port
//go4t:inputs Spec.Paused Spec.Storage Spec.Credentials
`

func readWebBinding(source string) (webBinding, error) {
	file, err := parseControllerInput(source)
	if err != nil {
		return webBinding{}, err
	}
	return parseWebBinding(file)
}

func TestWebBindingDirectives(t *testing.T) {
	b, err := readWebBinding(webBindingSource + `law pause(o Observation) requires o.suspended { intent(o) == Pause }`)
	if err != nil {
		t.Fatal(err)
	}
	if b.pkg != "storefront" || b.pos.Line != 3 || b.pos.Col != 1 {
		t.Fatalf("wrong package or binding location: %s at %s", b.pkg, b.pos)
	}
	for _, line := range strings.Split(strings.TrimSpace(webBindingSource), "\n")[1:] {
		key := strings.Fields(line)[0]
		for _, tc := range []struct{ source, problem string }{
			{strings.Replace(webBindingSource, line, "", 1), "missing " + key},
			{webBindingSource + line, "duplicate " + key},
			{strings.Replace(webBindingSource, line, line+" Extra", 1), key},
			{strings.Replace(webBindingSource, line, key, 1), key},
		} {
			if _, err := readWebBinding(tc.source); err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Errorf("%s: expected %q, got %v", tc.source, tc.problem, err)
			}
		}
	}
}

func TestWebBindingRejectsMalformedInput(t *testing.T) {
	for _, tc := range []struct{ from, to, problem string }{
		{"package storefront", "package main", "library package"},
		{"package storefront", "package storefront\nimport \"api\"", "cannot import"},
		{"package storefront", "package storefront\nfunc decide(x Bool) Bool { x }", "intent laws"},
		{"package storefront", "package storefront\ntype Extra = Other", "intent laws"},
		{"\n//go4t:ready", " //go4t:ready", "own line"},
		{"//go4t:ready", "//go4t:cleanup", "unknown"},
		{"//go4t:ready", "//go4t:owned-config-map", "unknown"},
		{"example.org/apps/v1.Application", "Application", "primary"},
		{"example.org/apps/v1.Application", "../apps.Application", "primary"},
		{"example.org/apps/v1.Application", "example.org//apps.Application", "primary"},
		{"example.org/data/v1.Database", "example.org/data/v1.database", "database"},
		{"example.org/data/v1.Database", "example.org/data/v1.*Database", "database"},
		{"example.org/data/v1.Database", "example.org/apps/v1.Application", "distinct"},
		{"Spec.Paused", "Spec.paused", "exported"},
		{"Spec.Credentials", "Spec..Credentials", "exported"},
		{"Spec.Storage", "Spec.Storage[0]", "exported"},
		{"Spec.Config", "Spec.Config()", "exported"},
		{"Status.Checks", "Status.", "exported"},
		{"Status.Checks", "Spec.Checks", "under Status"},
	} {
		src := strings.Replace(webBindingSource, tc.from, tc.to, 1)
		if _, err := readWebBinding(src); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: expected %q, got %v", src, tc.problem, err)
		}
	}
}

// Build a single go/types universe for the API declarations. In particular,
// different packages' identically spelled UID and Condition are not aliases.
type webPackages map[string]*types.Package

func (p webPackages) Import(path string) (*types.Package, error) {
	if api := p[path]; api != nil {
		return api, nil
	}
	return nil, fmt.Errorf("unknown import %q", path)
}

func (p webPackages) declare(t *testing.T, path, src string) {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "api.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	cfg := types.Config{Importer: p}
	p[path], err = cfg.Check(path, set, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
}

func TestWebBindingTotalProjections(t *testing.T) {
	packages := webPackages{}
	packages.declare(t, kubeMetaPath, `package v1; type Condition struct{ Type string }`)
	packages.declare(t, kubeTypesPath, `package types; type UID string`)
	packages.declare(t, "example.org/data/v1", `package v1
		import meta "k8s.io/apimachinery/pkg/apis/meta/v1"
		type Status struct{ Conditions []meta.Condition }
		type Database struct{ Status Status }
		type Optional struct{ Status *Status }
		type Legacy struct{ Status struct{ Conditions []*meta.Condition } }
		type Hidden struct{ Status Status `+"`json:\"-\"`"+` }
		type Renamed struct{ Status Status `+"`json:\"spec\"`"+` }
	`)
	packages.declare(t, "example.org/apps/v1", `package v1
		import meta "k8s.io/apimachinery/pkg/apis/meta/v1"
		import "k8s.io/apimachinery/pkg/types"
		type Application struct{ Spec Spec; Status Status `+"`json:\"status,omitempty\"`"+` }
		type Same = Application
		type UID string
		type Condition struct{ Type string }
		type Ignored struct{ Promoted []meta.Condition }
		type Status struct{
			Checks []meta.Condition
			Other []Condition
			Hidden []meta.Condition `+"`json:\"-\"`"+`
			Ignored `+"`json:\"-\"`"+`
		}
		type Flags struct{ Promoted bool }
		type Ref struct{ Name string; UID string }
		type Workload struct{ Image, Config string; Replicas, Port int32 }
		type Spec struct{
			Workload
			*Flags
			Paused bool
			Storage Ref
			Credentials struct{ Name string; UID types.UID }
			Optional *Ref
			Backup *Workload
			Partial struct{ Name string }
			BadName struct{ Name *string; UID string }
			Numeric struct{ Name string; UID int }
			Foreign struct{ Name string; UID UID }
			Count int
		}
		func (Spec) IsPaused() bool { return true }
	`)
	b, err := readWebBinding(webBindingSource)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.checkAPI(packages); err != nil {
		t.Fatalf("valid string and types.UID references: %v", err)
	}
	for _, tc := range []struct{ from, to, problem string }{
		{".Application", ".Missing", "unknown primary type"},
		{".Database", ".Missing", "unknown database type"},
		{"example.org/data/v1.Database", "example.org/apps/v1.Same", "distinct"},
		{".Database", ".Optional", "Optional.Status.Conditions"},
		{".Database", ".Legacy", "Legacy.Status.Conditions"},
		{".Database", ".Hidden", "excluded from JSON"},
		{".Database", ".Renamed", "does not project to status"},
		{"Status.Checks", "Status.Other", "Application.Status.Other"},
		{"Status.Checks", "Status.Hidden", "excluded from JSON"},
		{"Status.Checks", "Status.Promoted", "excluded from JSON"},
		{"Spec.Paused", "Spec.Promoted", "non-pointer"},
		{"Spec.Paused", "Spec.IsPaused", "Spec.IsPaused"},
		{"Spec.Storage", "Spec.Optional", "Spec.Optional.Name"},
		{"Spec.Storage", "Spec.Partial", "Spec.Partial.UID"},
		{"Spec.Credentials", "Spec.BadName", "Spec.BadName.Name"},
		{"Spec.Credentials", "Spec.Numeric", "Spec.Numeric.UID"},
		{"Spec.Credentials", "Spec.Foreign", "Spec.Foreign.UID"},
		{"Spec.Config", "Spec.Backup.Config", "non-pointer"},
		{"Spec.Image", "Spec.Missing", "Spec.Missing"},
		{"Spec.Replicas", "Spec.Count", "expected int32"},
		{"Spec.Port", "Spec.Config", "expected int32"},
	} {
		src := strings.Replace(webBindingSource, tc.from, tc.to, 1)
		b, err := readWebBinding(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.checkAPI(packages); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: expected %q, got %v", src, tc.problem, err)
		}
	}
}

// Package nativesynth coordinates checked synthesis and executable validation.
package nativesynth

import (
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/parser"
)

type directive struct {
	kind, key, value string
	pos              ast.Pos
}

func directives(file *ast.File) ([]directive, error) {
	var bindings []directive
	for _, c := range file.Comments {
		text, ok := strings.CutPrefix(strings.TrimSpace(strings.TrimPrefix(c.Text, "//")), "go4t:")
		if !ok {
			continue
		}
		kind, arg, _ := strings.Cut(text, " ")
		d := directive{kind: kind, pos: c.Pos}
		switch kind {
		case "stage":
			fields := strings.Fields(arg)
			if len(fields) == 2 {
				d.key, d.value = fields[0], fields[1]
			}
		case "from", "fact", "yield":
			key, val, ok := strings.Cut(arg, "=")
			if ok {
				d.key, d.value = strings.TrimSpace(key), strings.TrimSpace(val)
			}
		default:
			return nil, fmt.Errorf("%s: unknown native directive //go4t:%s", c.Pos, kind)
		}
		if c.Trailing || d.key == "" || d.value == "" {
			return nil, fmt.Errorf("%s: malformed or trailing //go4t:%s", c.Pos, kind)
		}
		bindings = append(bindings, d)
	}
	return bindings, nil
}

func unsupportedPlan(pos ast.Pos, message string) error {
	return &synth.Failure{Phase: "planning", Outcome: "UNSUPPORTED", Err: fmt.Errorf("%s: %s", pos, message)}
}

// checkedStage reuses the ordinary emitter and its statement-preservation
// gate. Native lowering sees only the function parsed from the checked bytes.
func checkedStage(table *synth.Table, auto bool) (native.Stage, synth.Evidence, error) {
	t := table.Target
	var stage native.Stage
	var evidence synth.Evidence
	unsupported := func(message string) error {
		if auto {
			return unsupportedPlan(t.Pos, message)
		}
		return fmt.Errorf("%s: UNSUPPORTED: %s", t.Pos, message)
	}
	if len(table.Axes) == 0 || table.Axes[0].Field == "" {
		return stage, evidence, unsupported("native synthesis requires one flat Bool record")
	}
	stage.Target, stage.Alias = t.Name, t.Name
	stage.Record = t.Params[0].Type.(*ast.TypeName).Name
	stage.Result = t.Ret.(*ast.TypeName).Name
	stage.Outcomes = table.Domains[stage.Result]
	for _, a := range table.Axes {
		if a.Type != "Bool" {
			return stage, evidence, unsupported("native field " + a.Field + " is not Bool")
		}
		stage.Axes = append(stage.Axes, a.Field)
	}
	src, evidence, err := synth.EmitWithPlan(table, auto)
	if err != nil {
		return stage, evidence, err
	}
	file, err := parser.Parse(string(src))
	if err != nil {
		return stage, evidence, err
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name == t.Name {
			stage.Source, stage.Root = src, fn.Body.Result
			stage.Facts = make([]native.Expr, len(stage.Axes))
			return stage, evidence, nil
		}
	}
	return stage, evidence, fmt.Errorf("missing checked target %s", t.Name)
}

func (r *Report) upstream(path string, d directive) (native.Stage, error) {
	var empty native.Stage
	if !token.IsIdentifier(d.key) || d.key == "_" || !filepath.IsLocal(d.value) || filepath.Clean(d.value) != d.value || strings.Contains(d.value, "\\") || filepath.Ext(d.value) != ".gt" {
		return empty, fmt.Errorf("%s: invalid stage alias or path", d.pos)
	}
	base, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return empty, err
	}
	name := filepath.Join(base, d.value)
	// Disallow symlinks in the relative portion; neither an alias of the
	// entry nor a redirect outside the entry directory can be a local stage.
	real, err := filepath.EvalSymlinks(name)
	if err != nil {
		return empty, err
	}
	if real != name {
		return empty, fmt.Errorf("%s: stage path traverses a symlink", d.pos)
	}
	info, err := os.Stat(name)
	if err != nil {
		return empty, err
	}
	entry, err := os.Stat(path)
	if err != nil {
		return empty, err
	}
	if !info.Mode().IsRegular() || os.SameFile(info, entry) {
		return empty, fmt.Errorf("%s: expected a distinct regular stage file", d.pos)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return empty, err
	}
	if r.Contract != nil {
		r.upstreamPath, r.upstreamDigest = name, digest(data)
	}
	t, err := synth.Analyze(string(data))
	if err != nil {
		return empty, fmt.Errorf("%s: %w", name, err)
	}
	if ds, err := directives(t.File); err != nil {
		return empty, fmt.Errorf("%s: %w", name, err)
	} else if len(ds) > 0 {
		return empty, fmt.Errorf("%s:%s: upstream stages cannot declare native bindings", name, ds[0].pos)
	}
	s, evidence, err := checkedStage(t, false)
	s.Alias = d.key
	r.recordStage(s, evidence, err, true)
	if err != nil {
		return empty, fmt.Errorf("%s: %w", name, err)
	}
	if s.Result != "Bool" {
		return empty, fmt.Errorf("%s: upstream stage must return Bool", d.pos)
	}
	return s, nil
}

func (r *Report) assemble(req Request) (*native.Plan, error) {
	t, err := synth.Analyze(string(req.Source))
	if err != nil {
		return nil, err
	}
	ds, err := directives(t.File)
	if err != nil {
		return nil, err
	}
	qualified := false
	for _, d := range ds {
		if req.AutoPlan && (d.kind == "stage" || d.kind == "from") {
			return nil, unsupportedPlan(d.pos, "--plan auto cannot be combined with //go4t:"+d.kind)
		}
		qualified = qualified || d.kind == "stage"
	}
	entry, evidence, err := checkedStage(t, req.AutoPlan)
	// Check the entry first, but keep evidence in native execution order
	// even when a later upstream check or connection fails.
	defer r.recordStage(entry, evidence, err, qualified)
	if err != nil {
		return nil, err
	}
	p := &native.Plan{Yields: make(map[string]native.Expr)}
	for _, d := range ds {
		if d.kind != "stage" {
			continue
		}
		if len(p.Stages) != 0 || d.key == entry.Alias {
			return nil, fmt.Errorf("%s: expected at most one distinct upstream stage", d.pos)
		}
		s, err := r.upstream(req.Input, d)
		if err != nil {
			return nil, err
		}
		p.Stages = append(p.Stages, s)
	}
	p.Stages = append(p.Stages, entry)
	linked := false
	for _, d := range ds {
		expr := native.Expr{Text: d.value, Pos: d.pos}
		switch d.kind {
		case "stage":
			continue
		case "yield":
			if _, ok := p.Yields[d.key]; ok || !slices.Contains(entry.Outcomes, d.key) {
				return nil, fmt.Errorf("%s: duplicate or unknown yield %s", d.pos, d.key)
			}
			p.Yields[d.key] = expr
		case "from", "fact":
			alias, field, _ := strings.Cut(d.key, ".")
			i := slices.IndexFunc(p.Stages, func(s native.Stage) bool { return s.Alias == alias })
			if i < 0 {
				return nil, fmt.Errorf("%s: unknown stage %s", d.pos, alias)
			}
			stage := &p.Stages[i]
			j := slices.Index(stage.Axes, field)
			if j < 0 || stage.Facts[j].Text != "" || stage.Facts[j].From {
				return nil, fmt.Errorf("%s: duplicate or unknown fact %s", d.pos, d.key)
			}
			if d.kind == "from" {
				if i != 1 || linked || d.value != p.Stages[0].Alias+"."+p.Stages[0].Target {
					return nil, fmt.Errorf("%s: invalid stage connection %s = %s", d.pos, d.key, d.value)
				}
				linked, expr.From, expr.Text = true, true, ""
			}
			stage.Facts[j] = expr
		}
	}
	if len(p.Stages) > 1 && !linked {
		return nil, fmt.Errorf("unused stage %s", p.Stages[0].Alias)
	}
	return p, nil
}

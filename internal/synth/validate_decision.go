package synth

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/reoring/go4t/ast"
)

// decisionReader interprets the actual expression on original record values.
// Its only bit positions are the full-table strides, never projected indices.
type decisionReader struct {
	root                   ast.Expr
	binder, record, result string
	stride                 map[string]int
	enum                   map[string]bool
	cut, rest              int // fields actually read by each side of the wire
}

func validateDecision(t *Table, root ast.Expr, report *PlanReport) error {
	_, err := checkedDecision(t, root, report)
	return err
}

// A plan report is optional, agreement with every original row is not.
func checkedDecision(t *Table, root ast.Expr, report *PlanReport) (*decisionReader, error) {
	if report != nil {
		report.Validated = 0
	}
	d, err := readDecision(t, root)
	if err != nil {
		return nil, err
	}
	if report != nil {
		err = d.validatePlan(t, report)
	} else {
		_, err = d.checkRows(t)
	}
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (d *decisionReader) validatePlan(t *Table, report *PlanReport) error {
	if err := d.declarations(t); err != nil {
		return err
	}
	if report.Rows != len(t.Results) || len(report.Axes) != len(t.Axes) {
		return fmt.Errorf("decision report does not cover the original input domain")
	}
	var unused, cut, rest []string
	for i, axis := range t.Axes {
		if report.Axes[i] != axis.Field {
			return fmt.Errorf("decision axis %d: expected %s", i, axis.Field)
		}
		// Compare pairs in the solved table, independently of both the
		// reported support and the selectors present in the tree.
		used := false
		for row, value := range t.Results {
			if row&axis.Stride == 0 && value != t.Results[row+axis.Stride] {
				used = true
				break
			}
		}
		if used != ((d.cut|d.rest)&axis.Stride != 0) {
			return fmt.Errorf("decision reads do not match semantic support for %s", axis.Field)
		}
		switch {
		case !used:
			unused = append(unused, axis.Field)
		case d.cut&axis.Stride != 0:
			cut = append(cut, axis.Field)
		default:
			rest = append(rest, axis.Field)
		}
	}
	if !slices.Equal(report.Unused, unused) || !slices.Equal(report.Cut, cut) || !slices.Equal(report.Rest, rest) {
		return fmt.Errorf("decision report has incorrect field partition or order")
	}
	if d.cut == 0 {
		if report.Shape != "flat" || report.Polarity != "" || !slices.Equal(report.TableSizes, []int{1 << len(rest)}) {
			return fmt.Errorf("invalid flat decision metadata")
		}
	} else if report.Shape != "cut" || report.Polarity != cutPolarity || !slices.Equal(report.TableSizes, []int{1 << len(cut), 2 << len(rest)}) {
		return fmt.Errorf("invalid cut decision metadata")
	}
	validated, err := d.checkRows(t)
	report.Validated = validated
	return err
}

func (d *decisionReader) checkRows(t *Table) (int, error) {
	for row, want := range t.Results {
		if got := d.value(d.root, row); got != want {
			return row, fmt.Errorf("decision row %d: expected %s, got %s", row, want, got)
		}
	}
	return len(t.Results), nil
}

// Compare the resolved layout with the original declaration, including fields
// that are never selected. Neither the report nor an abbreviated table can
// supply a missing field or change the return domain.
func (d *decisionReader) declarations(t *Table) error {
	var input, output *ast.TypeDecl
	for _, decl := range t.File.Decls {
		if typ, ok := decl.(*ast.TypeDecl); ok {
			switch typ.Name {
			case d.record:
				input = typ
			case d.result:
				output = typ
			}
		}
	}
	if input == nil || len(input.Ctors) != 1 || len(input.Ctors[0].Fields) != len(t.Axes) || len(input.Ctors[0].FieldNames) != len(t.Axes) {
		return fmt.Errorf("invalid decision input layout")
	}
	for i, axis := range t.Axes {
		field, ok := input.Ctors[0].Fields[i].(*ast.TypeName)
		if !ok || field.Name != "Bool" || len(field.Args) != 0 || input.Ctors[0].FieldNames[i] != axis.Field {
			return fmt.Errorf("decision axis %d differs from input declaration", i)
		}
	}
	if d.result != "Bool" {
		if output == nil || len(output.Ctors) != len(d.enum) {
			return fmt.Errorf("invalid decision result domain %s", d.result)
		}
		for i, ctor := range output.Ctors {
			if len(ctor.Fields) != 0 || ctor.Name != t.Domains[d.result][i] {
				return fmt.Errorf("decision result differs from constructor %s", ctor.Name)
			}
		}
	}
	return nil
}

func readDecision(t *Table, root ast.Expr) (*decisionReader, error) {
	if len(t.Target.Params) != 1 || len(t.Axes) == 0 || !slices.Equal(t.Domains["Bool"], []string{"false", "true"}) {
		return nil, fmt.Errorf("expected one nonempty Bool record")
	}
	param := t.Target.Params[0]
	record, inputOK := param.Type.(*ast.TypeName)
	result, outputOK := t.Target.Ret.(*ast.TypeName)
	if !inputOK || !outputOK || len(record.Args) != 0 || len(result.Args) != 0 || len(t.Domains[result.Name]) == 0 {
		return nil, fmt.Errorf("invalid decision signature")
	}
	d := &decisionReader{root: root, binder: param.Name, record: record.Name, result: result.Name, stride: make(map[string]int, len(t.Axes))}
	rows := 1
	for i := len(t.Axes) - 1; i >= 0; i-- {
		a := t.Axes[i]
		if rows > maxRows/2 || a.Stride != rows || a.Type != "Bool" || a.Parameter != param.Name || a.Field == "" || d.stride[a.Field] != 0 {
			return nil, fmt.Errorf("invalid decision axis %d (%s)", i, a.Field)
		}
		d.stride[a.Field] = rows
		rows *= 2
	}
	if len(t.Results) != rows {
		return nil, fmt.Errorf("decision table: expected %d rows, got %d", rows, len(t.Results))
	}
	if d.result != "Bool" {
		d.enum = make(map[string]bool, len(t.Domains[d.result]))
		for _, name := range t.Domains[d.result] {
			d.enum[name] = true
		}
	}
	if outer, ok := root.(*ast.Match); ok {
		if upstream, ok := outer.Scrut.(*ast.Match); ok {
			if !decisionArms(outer) {
				return nil, fmt.Errorf("invalid Boolean wire arms")
			}
			if err := d.tree(upstream, rows, "Bool", &d.cut); err != nil {
				return nil, err
			}
			for _, arm := range outer.Arms {
				if err := d.tree(arm.Body, rows, d.result, &d.rest); err != nil {
					return nil, err
				}
			}
			if d.rest == 0 || d.cut&d.rest != 0 {
				return nil, fmt.Errorf("decision cut must partition the fields into disjoint nonempty sides")
			}
			if d.value(upstream, 0) != "false" {
				return nil, fmt.Errorf("decision row 0: expected false on the Boolean wire")
			}
			return d, nil
		}
	}
	return d, d.tree(root, rows, d.result, &d.rest)
}

func decisionArms(m *ast.Match) bool {
	if len(m.Arms) != 2 || m.SourceArms != nil {
		return false
	}
	for i, arm := range m.Arms {
		p, ok := arm.Pat.(*ast.PLit)
		if !ok || arm.Guard != nil {
			return false
		}
		if b, ok := p.X.(*ast.BoolLit); !ok || b.Value != (i == 1) {
			return false
		}
	}
	return true
}

func (d *decisionReader) field(expr ast.Expr, binder string) int {
	f, ok := expr.(*ast.Field)
	if !ok || f.Index != -1 {
		return 0
	}
	x, ok := f.X.(*ast.Ident)
	if !ok || x.Name != binder || x.Placeholder {
		return 0
	}
	return d.stride[f.Name]
}

func (d *decisionReader) literal(expr ast.Expr, typ string) (string, bool) {
	if b, ok := expr.(*ast.BoolLit); ok && typ == "Bool" {
		return strconv.FormatBool(b.Value), true
	}
	if c, ok := expr.(*ast.Ident); ok && typ != "Bool" && !c.Placeholder && d.enum[c.Name] {
		return c.Name, true
	}
	return "", false
}

// A direct tree may skip fields, but may never revisit one along a path or
// introduce another computed selector. Check both arms before interpreting it.
func (d *decisionReader) tree(expr ast.Expr, before int, typ string, reads *int) error {
	m, ok := expr.(*ast.Match)
	if !ok {
		if _, ok := d.literal(expr, typ); !ok {
			return fmt.Errorf("expected a decision leaf of type %s", typ)
		}
		return nil
	}
	bit := d.field(m.Scrut, d.binder)
	if bit == 0 || bit >= before || !decisionArms(m) {
		return fmt.Errorf("invalid or out-of-order decision split")
	}
	*reads |= bit
	for _, arm := range m.Arms {
		if err := d.tree(arm.Body, bit, typ, reads); err != nil {
			return err
		}
	}
	return nil
}

// Only called after tree has checked the complete expression and arm order.
func (d *decisionReader) value(expr ast.Expr, row int) string {
	value, _ := d.residual(expr, cube{fixed: -1, positive: row})
	return value
}

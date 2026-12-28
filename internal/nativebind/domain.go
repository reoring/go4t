package nativebind

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/types"
	"math"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/reoring/go4t/internal/native"
)

// ErrLimit means the complete raw Cartesian product cannot run within the budget.
var ErrLimit = errors.New("raw domain limit exceeded")

type domainField struct {
	axis *native.Axis
	typ  *types.Basic
	bits int
	// Keys are decoded strings, exact decimal json.Numbers or Booleans. A
	// true entry has been named by a literal comparison in the projection.
	values map[json.Token]bool
}

// Domain validates the original Go argument's axes without materializing the
// product. Only nil data means no domain file was supplied.
func Domain(p *native.Plan, data []byte, limit uint64) (native.Domain, error) {
	input := p.Ref.Input
	record, ok := input.Underlying().(*types.Struct)
	n := 1
	if ok {
		n = record.NumFields()
	}
	d := native.Domain{Axes: make([]native.Axis, n), Expected: 1}
	fields := make(map[string]domainField, n)
	sizes := types.StdSizes{WordSize: int64(p.Ref.IntBits / 8), MaxAlign: 8}
	for i := range d.Axes {
		a := &d.Axes[i]
		a.Path = "x"
		t := input
		if record != nil {
			field := record.Field(i)
			a.Path += "." + field.Name()
			t = field.Type()
		}
		basic, ok := t.Underlying().(*types.Basic)
		if !ok || basic.Info()&(types.IsBoolean|types.IsString|types.IsInteger) == 0 {
			return native.Domain{}, fmt.Errorf("unsupported raw domain type %s for %s", t, a.Path)
		}
		f := domainField{axis: a, typ: basic, values: make(map[json.Token]bool)}
		switch basic.Kind() {
		case types.Bool:
			a.Values = []json.RawMessage{json.RawMessage("false"), json.RawMessage("true")}
			f.values[false], f.values[true] = false, false
		case types.String:
		default:
			f.bits = int(sizes.Sizeof(basic)) * 8
		}
		fields[a.Path] = f
	}
	if data != nil {
		if err := readDomain(data, fields); err != nil {
			return native.Domain{}, err
		}
	}
	for _, a := range d.Axes {
		if len(a.Values) == 0 {
			return native.Domain{}, fmt.Errorf("missing raw domain for %s", a.Path)
		}
	}
	for _, c := range p.Comparisons {
		if err := checkDomainComparison(fields, c); err != nil {
			return native.Domain{}, err
		}
	}
	for _, a := range d.Axes {
		f := fields[a.Path]
		if f.typ.Kind() != types.Bool && !f.hasOther() {
			return native.Domain{}, fmt.Errorf("raw domain for %s needs a value other than the compared literals", a.Path)
		}
		width := uint64(len(a.Values))
		if d.Expected > math.MaxUint64/width {
			return native.Domain{}, fmt.Errorf("%w: product overflows uint64", ErrLimit)
		}
		d.Expected *= width
	}
	if d.Expected > limit {
		return native.Domain{}, fmt.Errorf("%w: %d inputs exceed %d", ErrLimit, d.Expected, limit)
	}
	return d, nil
}

// Read object keys as tokens: decoding straight into a map loses repeated
// keys, including ones with different spellings of the same Unicode text.
func readDomain(data []byte, fields map[string]domainField) error {
	dec, err := domainDecoder(data)
	if err != nil {
		return err
	}
	if open, _ := dec.Token(); open != json.Delim('{') {
		return errors.New("expected a raw domain object")
	}
	for dec.More() {
		key, _ := dec.Token() // domainDecoder checked the complete JSON syntax.
		path := key.(string)
		f, ok := fields[path]
		if !ok {
			return fmt.Errorf("unknown raw domain field %q", path)
		}
		if f.typ.Kind() == types.Bool {
			return fmt.Errorf("raw domain for %s is implicit: both Boolean values", path)
		}
		if len(f.axis.Values) != 0 {
			return fmt.Errorf("duplicate raw domain field %q", path)
		}
		if open, _ := dec.Token(); open != json.Delim('[') || !dec.More() {
			return fmt.Errorf("expected a nonempty raw domain array for %s", path)
		}
		for dec.More() {
			v, err := f.value(dec)
			if err != nil {
				return fmt.Errorf("%s[%d]: %w", path, len(f.axis.Values), err)
			}
			if _, duplicate := f.values[v]; duplicate {
				return fmt.Errorf("duplicate raw domain value for %s: %v", path, v)
			}
			f.values[v] = false
			raw, err := json.Marshal(v)
			if err != nil {
				return err
			}
			// An interior BOM is valid JSON but illegal in Go source.
			if bytes.Contains(raw, []byte("\ufeff")) {
				raw = bytes.ReplaceAll(raw, []byte("\ufeff"), []byte(`\ufeff`))
			}
			f.axis.Values = append(f.axis.Values, raw)
		}
		dec.Token() // ']'
	}
	return nil
}

func (f domainField) value(dec *json.Decoder) (json.Token, error) {
	v, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch x := v.(type) {
	case bool:
		if f.typ.Kind() == types.Bool {
			return x, nil
		}
	case string:
		if f.typ.Kind() == types.String {
			return x, nil
		}
	case json.Number:
		if f.bits != 0 {
			if f.typ.Info()&types.IsUnsigned != 0 {
				_, err = strconv.ParseUint(string(x), 10, f.bits)
			} else {
				_, err = strconv.ParseInt(string(x), 10, f.bits)
			}
			if err == nil {
				if x == "-0" {
					return json.Number("0"), nil
				}
				return x, nil
			}
		}
	}
	return nil, fmt.Errorf("expected an exact %s value", f.typ)
}

func (f domainField) hasOther() bool {
	for _, compared := range f.values {
		if !compared {
			return true
		}
	}
	return false
}

func checkDomainComparison(fields map[string]domainField, c native.Comparison) error {
	left, ok := fields[c.Left]
	if !ok {
		return fmt.Errorf("unknown raw comparison field %q", c.Left)
	}
	if c.Right == "" {
		dec, err := domainDecoder(c.Literal)
		if err != nil {
			return fmt.Errorf("literal for %s: %w", c.Left, err)
		}
		v, err := left.value(dec)
		if err != nil {
			return fmt.Errorf("literal for %s: %w", c.Left, err)
		}
		if _, found := left.values[v]; !found {
			return fmt.Errorf("raw domain for %s is missing compared literal %s", c.Left, c.Literal)
		}
		left.values[v] = true
		return nil
	}
	right, ok := fields[c.Right]
	if !ok {
		return fmt.Errorf("unknown raw comparison field %q", c.Right)
	}
	if c.Left == c.Right {
		return nil // Unequal values are impossible for the same input slot.
	}
	if left.typ.Kind() == types.String {
		for _, f := range [...]domainField{left, right} {
			if _, missing := f.values[""]; !missing || len(f.values) < 3 {
				return fmt.Errorf("raw domain for %s needs the empty string and two distinct nonempty revisions", f.axis.Path)
			}
		}
	}
	// In the full product a shared value witnesses equality; any second
	// choice on either side witnesses inequality. Empty revisions alone do
	// not exercise an equal pair of known heads.
	if len(left.values) > 1 || len(right.values) > 1 {
		for v := range left.values {
			if _, shared := right.values[v]; shared && v != "" {
				return nil
			}
		}
	}
	return fmt.Errorf("raw domains for %s and %s need equal and unequal witnesses", c.Left, c.Right)
}

func domainDecoder(data []byte) (*json.Decoder, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, errors.New("invalid raw domain JSON or UTF-8")
	}
	// encoding/json silently replaces lone UTF-16 surrogates with U+FFFD.
	// json.Valid guarantees each escape has the necessary digits.
	for rest := data; ; {
		i := bytes.IndexByte(rest, '\\')
		if i < 0 {
			break
		}
		if rest[i+1] != 'u' {
			rest = rest[i+2:]
			continue
		}
		u, _ := strconv.ParseUint(string(rest[i+2:i+6]), 16, 16)
		rest = rest[i+6:]
		if utf16.IsSurrogate(rune(u)) {
			if !bytes.HasPrefix(rest, []byte(`\u`)) {
				return nil, errors.New("unpaired surrogate in raw domain JSON")
			}
			v, _ := strconv.ParseUint(string(rest[2:6]), 16, 16)
			if utf16.DecodeRune(rune(u), rune(v)) == utf8.RuneError {
				return nil, errors.New("unpaired surrogate in raw domain JSON")
			}
			rest = rest[6:]
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec, nil
}

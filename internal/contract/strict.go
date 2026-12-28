package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"

	"github.com/reoring/go4t/internal/losslessjson"
)

// DecodeStrict accepts exactly one JSON value. UseNumber keeps raw witnesses
// lossless, including integers outside the exact range of float64.
func DecodeStrict(data []byte, dst any) error {
	return decodeStrict(data, dst, false)
}

func decodeStrict(data []byte, dst any, declaration bool) error {
	if err := losslessjson.Check(data); err != nil {
		return err
	}
	// encoding/json folds field names, merges duplicate objects and accepts
	// null for non-pointer fields. Inspect tokens before binding any values.
	s := scanner{
		Decoder:     json.NewDecoder(bytes.NewReader(data)),
		fields:      make(map[reflect.Type]map[string]reflect.Type),
		declaration: declaration,
	}
	s.UseNumber()
	if err := s.value(reflect.TypeOf(dst)); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

type scanner struct {
	*json.Decoder
	fields      map[reflect.Type]map[string]reflect.Type
	declaration bool // optional selectors and expressions may be absent, never blank
}

func deref(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// Anonymous structs promote their JSON fields (in particular verify.Report
// and Pins); a named object, map or interface starts a new key space.
func (s *scanner) object(t reflect.Type) map[string]reflect.Type {
	if fields := s.fields[t]; fields != nil {
		return fields
	}
	fields := make(map[string]reflect.Type, t.NumField())
	s.fields[t] = fields
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" && f.Anonymous && deref(f.Type).Kind() == reflect.Struct {
			maps.Copy(fields, s.object(deref(f.Type)))
			continue
		}
		if f.IsExported() {
			if name == "" {
				name = f.Name
			}
			fields[name] = f.Type
		}
	}
	return fields
}

// json.Valid and UseNumber guarantee token syntax, nesting and string keys.
// A nil type denotes arbitrary JSON under a witness, still checked recursively.
func (s *scanner) value(t reflect.Type) error {
	t = deref(t)
	token, _ := s.Token()
	switch token {
	case nil:
		return errors.New("null is not allowed")
	case json.Delim('{'):
		var fields map[string]reflect.Type
		var elem reflect.Type
		if t != nil && t.Kind() == reflect.Struct {
			fields = s.object(t)
		} else if t != nil && t.Kind() == reflect.Map {
			elem = t.Elem()
		}
		seen := make(map[string]bool)
		for s.More() {
			key, _ := s.Token()
			name := key.(string)
			if seen[name] {
				return fmt.Errorf("duplicate JSON key %q", name)
			}
			seen[name] = true
			if fields != nil {
				elem = fields[name]
				if elem == nil {
					return fmt.Errorf("unknown JSON field %q", name)
				}
			}
			if err := s.value(elem); err != nil {
				return err
			}
		}
		s.Token()
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for s.More() {
			if err := s.value(elem); err != nil {
				return err
			}
		}
		s.Token()
	default:
		if text, ok := token.(string); ok && s.declaration && strings.TrimSpace(text) == "" {
			return errors.New("empty string in declaration")
		}
	}
	return nil
}

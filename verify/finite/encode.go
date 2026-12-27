package finite

import (
	"encoding/json"
	"reflect"
	"unicode/utf8"

	"github.com/reoring/go4t/verify"
)

// Encode preserves the concrete constructor in a JSON witness. In particular
// two different nullary structs must not both be printed as {}. Compare and
// Replay keep the actual Go values for callers that don't cross this boundary.
func Encode(enc *json.Encoder, report verify.Report) error {
	if len(report.Inputs) != 0 {
		inputs := make([]any, len(report.Inputs))
		for i, value := range report.Inputs {
			inputs[i] = witness(reflect.ValueOf(value))
		}
		report.Inputs = inputs
	}
	report.Want = witness(reflect.ValueOf(report.Want))
	report.Got = witness(reflect.ValueOf(report.Got))
	return enc.Encode(report)
}

func witness(v reflect.Value) any {
	switch v.Kind() {
	case reflect.Interface:
		return witness(v.Elem())
	case reflect.Struct:
		t := v.Type()
		fields := make(map[string]any, v.NumField()+1)
		fields["$type"] = t.Name()
		for i := range v.NumField() {
			fields[t.Field(i).Name] = witness(v.Field(i))
		}
		return fields
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int64:
		return v.Int()
	case reflect.String:
		s := v.String()
		if !utf8.ValidString(s) {
			return map[string][]byte{"$bytes": []byte(s)}
		}
		return s
	default:
		return nil
	}
}

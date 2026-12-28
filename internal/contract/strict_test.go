package contract

import (
	"encoding/json"
	"testing"

	"github.com/reoring/go4t/verify"
)

func TestDecodeStrictModelReport(t *testing.T) {
	const raw = `{
		"verdict":"COUNTEREXAMPLE", "checked":2,
		"inputs":[{"Field":9223372036854775807,"field":"\ud800\udc00"}],
		"want":"", "got":"\\udc00",
		"contract":{
			"version":1,"tool":"v1","scope":"explore","target":"safe",
			"subject_sha256":"a","contract_sha256":"b","gate":"BLOCKED",
			"trace":{"mode":"search","alphabet":["Send"],"events":[],"sha256":"c"},
			"dependencies":[{"id":"send","statement":"sent once","status":"SUPPORTED",
				"receipts":[{"version":1,"test":"TestSend","build":"b1","scope":"local",
				"subject_sha256":"a","contract_sha256":"b","assumption":"send",
				"outcome":"SUPPORTED","artifact":"obs","artifact_sha256":"d"}]}]
		}
	}`
	var report ModelReport
	if err := DecodeStrict([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	if report.Verdict != verify.Counterexample || report.Contract.Trace.Events == nil ||
		report.Contract.Dependencies[0].Receipts[0].Build != "b1" || report.Want != "" || report.Got != `\udc00` {
		t.Fatalf("lost report fields: %+v", report)
	}
	obj := report.Inputs[0].(map[string]any)
	if obj["Field"] != json.Number("9223372036854775807") || obj["field"] != "\U00010000" {
		t.Fatalf("lossy input: %+v", obj)
	}
}

func TestDecodeStrictRejectsAmbiguity(t *testing.T) {
	for _, data := range []string{
		``, `{`, `null`, `{} {}`, `{} junk`, `{"checked":1.5}`,
		`{"verdict":"TESTED","\u0076erdict":"PROVED"}`,
		`{"Verdict":"PROVED"}`, `{"Report":{}}`, `{"extra":true}`,
		`{"contract":null}`, `{"events":[null]}`, `{"inputs":[{"x":null}]}`,
		`{"got":{"x":[{"a":true,"a":false}]}}`,
		`{"contract":{"trace":{"Events":[]}}}`, `{"contract":{"trace":{"extra":0}}}`,
		`{"contract":{"projection":[{"Verdict":"EXHAUSTIVE"}]}}`,
		`{"contract":{"projection":[{"row":{"a":true,"a":false}}]}}`,
		`{"contract":{"dependencies":[{"receipts":[{"Build":"wrong"}]}]}}`,
		`{"contract":{"dependencies":[{"evidence":{"test":"a","test":"b"}}]}}`,
		`{"reason":"\ud800"}`, `{"reason":"\udc00\ud800"}`, `{"reason":"\ud800\u005a"}`,
		`{"got":{"\udfff":1}}`, `{"reason":"` + "\xff" + `"}`,
	} {
		if err := DecodeStrict([]byte(data), new(ModelReport)); err == nil {
			t.Errorf("accepted invalid report %q", data)
		}
	}
}

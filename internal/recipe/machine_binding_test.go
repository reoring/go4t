package recipe

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/machinesynth"
)

const deliveryBinding = `{"kind":"ConfigDelivery","plural":"configdeliveries","events":{"Toggle":"T","Refresh":"R"},"configMap":{"when":"Enabled","key":"message"}}`

func TestHistoryBindingRejectsAmbiguousAuthority(t *testing.T) {
	var ir machinesynth.FiniteIR
	ir.Types.Event = []string{"Toggle", "Refresh"}
	ir.Types.State = []string{"Paused", "Enabled"}
	validate := func(s string) error {
		b, err := parseMachineBinding([]byte(s))
		if err != nil {
			return err
		}
		return b.validate(ir)
	}
	if err := validate(deliveryBinding); err != nil {
		t.Fatal(err)
	}
	if err := validate(strings.Replace(deliveryBinding, "ConfigDelivery", strings.Repeat("A", 59), 1)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to string }{
		{`"kind"`, `"Kind"`}, {`"kind"`, `"kind":"Other","kind"`},
		{`ConfigDelivery`, `Bad-Name`}, {`configdeliveries`, `Resources`},
		{`ConfigDelivery`, strings.Repeat("A", 60)},
		{`"Refresh":"R"`, `"Refresh":"T"`}, {`"R"`, `"XY"`}, {`"T"`, `"t"`},
		{`"T"`, `null`}, {`"T"`, `"\u0000"`}, {`"T"`, `"T","Toggle":"Z"`},
		{`"Toggle"`, `"Unknown"`}, {`,"Refresh":"R"`, ``}, {`"T"`, `"T","Extra":"X"`},
		{`"configMap"`, `"status":true,"configMap"`}, {`"configMap"`, `"configMap":null,"other"`},
		{`"configMap"`, `"configmap"`}, {`"Enabled"`, `"Live"`}, {`"message"`, `"../x"`},
		{`"message"`, `"..data"`}, {`"message"`, `"."`}, {`"message"`, `""`}, {`"message"`, `"` + strings.Repeat("a", 254) + `"`},
		{`,"key":"message"`, ``}, {`"when":"Enabled",`, ``}, {`"when"`, `"delete":true,"when"`},
		{`{"when":"Enabled","key":"message"}`, `null`},
	} {
		bad := strings.Replace(deliveryBinding, tc.from, tc.to, 1)
		if err := validate(bad); err == nil {
			t.Errorf("accepted incompatible binding: %s", bad)
		}
	}
}

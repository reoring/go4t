package verification

import (
	"strings"
	"testing"
)

func TestResolveProgressWithAdequacy(t *testing.T) {
	const declarations = `//go4t:reach Delivery
//go4t:reachable goal
//go4t:always goal head
//go4t:allowed legal
//go4t:taken credit
//go4t:scenario Demo goal
//go4t:at 1 deliver Ack
//go4t:property goal
`
	dir := t.TempDir()
	plan := strings.Replace(progressResolverPlan, "//go4t:progress", declarations+"//go4t:progress", 1)
	got, err := resolveProgress(progressResolverRequest(t, dir, progressResolverModel, plan))
	if err != nil || got.Trigger != "head" || got.Goal != "goal" || got.Allowed != "legal" || got.Taken != "credit" {
		t.Fatalf("lost shared edge selectors: %+v %v", got, err)
	}
	for _, bad := range []string{"//go4t:allowed legal", "//go4t:taken credit", "//go4t:tkaen credit"} {
		if _, err := resolveProgress(progressResolverRequest(t, dir, progressResolverModel, plan+bad+"\n")); err == nil {
			t.Fatalf("accepted duplicate or misspelled %s", bad)
		}
	}
}

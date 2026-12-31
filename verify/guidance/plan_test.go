package guidance_test

import (
	"slices"
	"testing"

	"github.com/reoring/go4t/verify/guidance"
)

func TestParseGuideSelection(t *testing.T) {
	comments := []string{
		"//go4t:guide other", "//go4t:target ignored",
		"//go4t:guide fill", "//go4t:target full", "an ordinary comment",
		"go4t:maximize depth", "//go4t:minimize depth", "//go4t:check safe",
		"//go4t:guide drain", "//go4t:target empty",
	}
	want := []guidance.Goal{{Kind: "target", Name: "full"}, {Kind: "maximize", Name: "depth"}, {Kind: "minimize", Name: "depth"}}
	if got, err := guidance.Parse(comments, "fill"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("selected %v, want %v: %v", got, want, err)
	}
	if got, err := guidance.Parse(comments, "absent"); err != nil || len(got) != 0 {
		t.Fatalf("unknown guide borrowed goals: %v, %v", got, err)
	}
}

func TestParseGuideRejectsInvalidPlans(t *testing.T) {
	const guide, target = "//go4t:guide fill", "//go4t:target full"
	for _, comments := range [][]string{
		{target}, {guide}, {guide, "//go4t:guide drain", target},
		{guide, target, guide}, {guide, target, target},
		{"//go4t:guide"}, {"//go4t:guide _private", target},
		{guide, "//go4t:target func"}, {guide, "//go4t:maximize size()"},
		{guide, "//go4t:minimize cost extra"},
	} {
		if goals, err := guidance.Parse(comments, "fill"); err == nil || len(goals) != 0 {
			t.Fatalf("accepted %q as %+v", comments, goals)
		}
	}
}

package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/reoring/go4t/internal/recipe"
)

type apiPaths struct{ binding, objects string }

func (p apiPaths) read() (recipe.APIInput, error) {
	binding, err := os.ReadFile(p.binding)
	if err != nil {
		return recipe.APIInput{}, err
	}
	in := recipe.APIInput{Binding: binding}
	if p.objects != "" {
		in.Objects, err = os.ReadFile(p.objects)
	}
	return in, err
}

func renderAPI(r *recipe.APIReport) string {
	var out strings.Builder
	fmt.Fprintf(&out, "\nAPI COMPATIBILITY (generated %s)\n", r.Before.APIVersion)
	issue := func(indent string, i recipe.Issue) {
		fmt.Fprintf(&out, "%s%s %s", indent, i.Reason, i.Field)
		if i.History != nil {
			fmt.Fprintf(&out, " history=%q", *i.History)
		}
		if i.From != "" {
			fmt.Fprintf(&out, " from=%q", i.From)
		}
		if i.To != "" {
			fmt.Fprintf(&out, " to=%q", i.To)
		}
		out.WriteByte('\n')
	}
	direction := func(name string, d recipe.APIDirection) {
		status := "COMPATIBLE"
		if !d.Compatible {
			status = "INCOMPATIBLE"
		}
		fmt.Fprintf(&out, "API %s: %s\n", name, status)
		for _, problem := range d.Issues {
			issue("  ", problem)
		}
		if d.Stored == nil {
			out.WriteString("  Stored objects: not checked\n")
			return
		}
		fmt.Fprintf(&out, "  Stored objects: %d checked, %d incompatible\n", d.Stored.Checked, d.Stored.Incompatible)
		for _, finding := range d.Stored.Findings {
			fmt.Fprintf(&out, "    %s/%s\n", finding.Namespace, finding.Name)
			for _, problem := range finding.Issues {
				issue("      ", problem)
			}
		}
	}
	direction("backward", r.Backward)
	direction("rollback", r.Rollback)
	return out.String()
}

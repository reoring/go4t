package guidance

import (
	"fmt"
	"go/token"
	"strings"
)

// Goal references a trusted, typed function. The generated driver binds its
// arguments and independently checks the result type. These are search hints,
// not additional safety predicates.
type Goal struct{ Kind, Name string }

// Parse reads standalone comment bodies in file order. A new declaration
// starts a new plan. A caller passes one file at a time to prevent leaking
// goals across source files. Empty selections are errors in the caller.
func Parse(comments []string, name string) ([]Goal, error) {
	var goals []Goal
	var current string
	found := false
	seen := make(map[string]bool)
	for _, text := range comments {
		parts := strings.Fields(strings.TrimSpace(strings.TrimPrefix(text, "//")))
		if len(parts) == 0 {
			continue
		}
		switch parts[0] {
		case "go4t:guide", "go4t:target", "go4t:maximize", "go4t:minimize":
		default:
			continue
		}
		if len(parts) != 2 || !token.IsIdentifier(parts[1]) || strings.HasPrefix(parts[1], "_") {
			return nil, fmt.Errorf("expected //%s NAME", parts[0])
		}
		if parts[0] == "go4t:guide" {
			current = parts[1]
			if current == name {
				if found {
					return nil, fmt.Errorf("duplicate guide %s", name)
				}
				found = true
			}
			continue
		}
		if current == "" {
			return nil, fmt.Errorf("%s requires a preceding //go4t:guide", parts[0])
		}
		if current != name {
			continue
		}
		key := parts[0] + ":" + parts[1]
		if seen[key] {
			return nil, fmt.Errorf("duplicate guide metric %s", parts[1])
		}
		seen[key] = true
		goals = append(goals, Goal{Kind: strings.TrimPrefix(parts[0], "go4t:"), Name: parts[1]})
	}
	if found && len(goals) == 0 {
		return nil, fmt.Errorf("guide %s is empty", name)
	}
	return goals, nil
}

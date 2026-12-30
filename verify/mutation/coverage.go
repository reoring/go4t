package mutation

import (
	"fmt"
	"strings"
)

// Coverage checks a property-by-mutant matrix. Uncovered lists mutants with
// no observed Caught, even if evidence is missing. Complete concerns the
// matrix, not the search: a wrong failure is a known miss, whereas an empty
// cell, invalid mutant, failed baseline or inconclusive run leaves a gap.
//
// Only a complete matrix with a full cover is searched. Each candidate set
// costs one budget unit. Properties is returned only for a certified minimum;
// declaration order breaks ties. The search can be exponential.
func Coverage(properties, mutants []string, cells [][]Outcome, budget int) (Cover, error) {
	if budget < 0 {
		return Cover{}, fmt.Errorf("negative coverage budget")
	}
	if err := checkNames("property", properties); err != nil {
		return Cover{}, err
	}
	if err := checkNames("mutant", mutants); err != nil {
		return Cover{}, err
	}
	if len(cells) != len(properties) {
		return Cover{}, fmt.Errorf("coverage has %d rows for %d properties", len(cells), len(properties))
	}
	out := Cover{Complete: true}
	hit := make([]bool, len(mutants))
	var rows []int
	for i, row := range cells {
		if len(row) != len(mutants) {
			return Cover{}, fmt.Errorf("coverage row %q has %d cells for %d mutants", properties[i], len(row), len(mutants))
		}
		useful := false
		for j, cell := range row {
			switch cell {
			case Caught:
				hit[j], useful = true, true
			case Survived, WrongFailure:
			case "", InvalidMutant, BaselineFailed, Inconclusive:
				out.Complete = false
			default:
				return Cover{}, fmt.Errorf("unknown coverage outcome %q for %q/%q", cell, properties[i], mutants[j])
			}
		}
		if useful {
			rows = append(rows, i)
		}
	}
	for j, caught := range hit {
		if !caught {
			out.Uncovered = append(out.Uncovered, mutants[j])
		}
	}
	if !out.Complete || len(out.Uncovered) != 0 {
		return out, nil
	}

	// Enumerate increasing cardinalities, without a machine-word mask limit.
	// One detecting row per mutant is already an upper bound on the minimum.
	indices := make([]int, min(len(rows), len(mutants)))
	for size := 1; size <= len(indices); size++ {
		set := indices[:size]
		for i := range set {
			set[i] = i
		}
		for {
			if out.Work == budget {
				out.Bounded = true
				return out, nil
			}
			out.Work++
			if covers(cells, rows, set) {
				out.Properties = make([]string, size)
				for i, index := range set {
					out.Properties[i] = properties[rows[index]]
				}
				out.Minimum = true
				return out, nil
			}
			// Increment the rightmost movable index and reset its suffix.
			i := size - 1
			for i >= 0 && set[i] == len(rows)-size+i {
				i--
			}
			if i < 0 {
				break
			}
			set[i]++
			for j := i + 1; j < size; j++ {
				set[j] = set[j-1] + 1
			}
		}
	}
	return out, nil
}

func checkNames(kind string, names []string) error {
	if len(names) == 0 {
		return fmt.Errorf("coverage requires at least one %s", kind)
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" || seen[name] {
			return fmt.Errorf("blank or duplicate coverage %s %q", kind, name)
		}
		seen[name] = true
	}
	return nil
}

func covers(cells [][]Outcome, rows, set []int) bool {
mutants:
	for j := range cells[0] {
		for _, i := range set {
			if cells[rows[i]][j] == Caught {
				continue mutants
			}
		}
		return false
	}
	return true
}

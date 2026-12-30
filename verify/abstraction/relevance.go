package abstraction

import (
	"context"
	"errors"

	"github.com/reoring/go4t/verify"
)

// Stable counting sort on a symbolic field. With the field of interest last
// in the sort key, equal projections are contiguous, as are repeated values
// within each projection. One more stable pass rotates the next field to last.
func relevanceOrder(f explainField, rows, out, counts []int) {
	counts = counts[:len(f.values)]
	clear(counts)
	for _, id := range f.ids {
		counts[id]++
	}
	at := 0
	for i, n := range counts {
		counts[i], at = at, at+n
	}
	for _, row := range rows {
		id := f.ids[row]
		out[counts[id]] = row
		counts[id]++
	}
}

type relevanceCount struct {
	pairs, split int
	left, right  int // first separating class pair, never published
}

func (c *relevanceCount) add(other relevanceCount) {
	if c.split == 0 && other.split != 0 {
		c.left, c.right = other.left, other.right
	}
	c.pairs += other.pairs
	c.split += other.split
}

// All other fields agree in this group. Compare each run of equal values to
// earlier runs in aggregate; scanning for a witness costs at most one pass.
func relevanceGroup(rows, values, classes, seen []int) relevanceCount {
	var c relevanceCount
	for i := 0; i < len(rows); {
		end := i + 1
		for end < len(rows) && values[rows[end]] == values[rows[i]] {
			end++
		}
		for _, row := range rows[i:end] {
			class := classes[row]
			c.pairs += i
			split := i - seen[class]
			if split != 0 && c.split == 0 {
				for _, other := range rows[:i] {
					if classes[other] != class {
						c.left, c.right = classes[other], class
						break
					}
				}
			}
			c.split += split
		}
		for _, row := range rows[i:end] {
			seen[classes[row]]++
		}
		i = end
	}
	for _, row := range rows {
		seen[classes[row]] = 0
	}
	return c
}

// Follow a checked distinguishing test, stopping at the first public
// difference. A difference in the current labels has the empty word.
func relevanceWitness(ctx context.Context, a Artifact, columns []string, left, right int) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for k, column := range columns {
		if explainBit(column, left) == explainBit(column, right) {
			continue
		}
		x := certificateContrast(ctx, a.Quotient, a.Certificate.Tests, k, left, right)
		if x.Verdict != verify.Counterexample {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, errors.New(x.Reason)
		}
		return x.Events, nil
	}
	return nil, errors.New("abstraction certificate lacks a separating test")
}

func relevance(ctx context.Context, fields []explainField, a Artifact, columns []string) ([]Relevance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	classes := a.Certificate.ClassOf
	rows, work := make([]int, len(classes)), make([]int, len(classes))
	for i := range rows {
		rows[i] = i
	}
	counts := make([]int, len(classes))
	contexts := make([][]relevanceCount, len(fields))
	for j, f := range fields {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(f.values) > 1 {
			contexts[j] = make([]relevanceCount, len(f.values))
		}
		relevanceOrder(f, rows, work, counts)
		rows, work = work, rows
	}
	seen := make([]int, len(a.Quotient.Rows))
	var result []Relevance
	witnesses := make(map[[2]int][]string)
	for j, f := range fields {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		same := func(x, y int) bool {
			for k, other := range fields {
				if k != j && other.ids[x] != other.ids[y] {
					return false
				}
			}
			return true
		}
		var total relevanceCount
		for i := 0; i < len(rows) && len(f.values) > 1; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			end := i + 1
			for end < len(rows) && same(rows[i], rows[end]) {
				end++
			}
			if end-i > 1 {
				c := relevanceGroup(rows[i:end], f.ids, classes, seen)
				total.add(c)
				for k, cells := range contexts {
					if k != j && len(cells) != 0 {
						cells[fields[k].ids[rows[i]]].add(c)
					}
				}
			}
			i = end
		}
		report := func(context string, c relevanceCount) error {
			r := Relevance{Field: f.name, Context: context, Pairs: c.pairs, Split: c.split}
			switch {
			case c.pairs == 0:
				r.Status = "NO_COMPARABLE_PAIR"
			case c.split == 0:
				r.Status = "IRRELEVANT_ON_REACHABLE_PAIRS"
			default:
				r.Status = "RELEVANT"
				key := [2]int{c.left, c.right}
				word, ok := witnesses[key]
				if !ok {
					var err error
					word, err = relevanceWitness(ctx, a, columns, c.left, c.right)
					if err != nil {
						return err
					}
					witnesses[key] = word
				}
				r.Witness = word
			}
			result = append(result, r)
			return nil
		}
		if err := report("", total); err != nil {
			return nil, err
		}
		for k, cells := range contexts {
			if k == j || total.pairs == 0 {
				continue
			}
			for id, c := range cells {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if err := report(fields[k].name+" == "+fields[k].values[id], c); err != nil {
					return nil, err
				}
			}
			clear(cells)
		}
		if j+1 < len(fields) {
			relevanceOrder(f, rows, work, counts)
			rows, work = work, rows
		}
	}
	return result, ctx.Err()
}

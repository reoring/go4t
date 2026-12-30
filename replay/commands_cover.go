package replay

import (
	"context"
	"fmt"
	"math"

	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
)

// Lift a quotient transition cover from actual reset histories. A covered
// class/input does not retire another origin of that input in the same class.
func (p *CommandPlan[Q]) cover(ctx context.Context, parents []commandParent, quotient a.Graph, remaining int) error {
	if remaining == 0 {
		remaining = math.MaxInt
	}
	cut := fmt.Errorf("%w: command path step limit", a.ErrLimit)
	used := make(map[*CommandEdge]bool, p.counts.Transitions)
	if len(p.cap.Histories) > 0 {
		index := p.commandIndex()
		for i, path := range p.cap.Histories {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(path) > remaining {
				return cut
			}
			remaining -= len(path)
			at := 0
			for j, name := range path {
				if err := ctx.Err(); err != nil {
					return err
				}
				event, ok := index[name]
				edge := p.rows[at].edge(event)
				if !ok || edge == nil {
					return fmt.Errorf("history %d command %d: %w", i, j+1, c.ErrUnavailable)
				}
				used[edge], at = true, edge.To
			}
			p.paths = append(p.paths, path)
		}
	}
	// Access paths use only the product BFS tree, never a jump to another
	// representative. Charge the whole prefix before materializing it.
	access := func(at int) ([]string, error) {
		depth := parents[at].depth
		if depth >= remaining {
			return nil, cut
		} // at least one more command
		remaining -= depth
		path := make([]string, depth, depth+1)
		for at != 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			parent := parents[at]
			edge := p.rows[parent.from].edge(parent.event)
			used[edge] = true
			path[parent.depth-1] = edge.Command
			at = parent.from
		}
		return path, nil
	}
	// Consume each quotient edge once, preferring loops before exiting a
	// class. The successor product row determines the next concrete origin.
	pending := make([][]int, len(quotient.Rows))
	for i, row := range quotient.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		pending[i] = make([]int, len(row.Edges))
		lo, hi := 0, len(row.Edges)
		for _, e := range row.Edges {
			if e.To == i {
				pending[i][lo] = e.Event
				lo++
			} else {
				hi--
				pending[i][hi] = e.Event
			}
		}
	}
	for i, row := range p.rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		for len(pending[row.Class]) > 0 {
			path, err := access(i)
			if err != nil {
				return err
			}
			at := i
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				class := p.rows[at].Class
				if len(pending[class]) == 0 {
					break
				}
				if remaining == 0 {
					return cut
				}
				remaining--
				event := pending[class][0]
				pending[class] = pending[class][1:]
				edge := p.rows[at].edge(event)
				path = append(path, edge.Command)
				used[edge], at = true, edge.To
			}
			p.paths = append(p.paths, path)
		}
	}
	for i, row := range p.rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		for j := range row.Edges {
			edge := &row.Edges[j]
			if used[edge] {
				continue
			}
			path, err := access(i)
			if err != nil {
				return err
			}
			remaining--
			p.paths = append(p.paths, append(path, edge.Command))
		}
	}
	if len(p.paths) == 0 {
		p.paths = [][]string{{}}
	} // isolated reset
	return nil
}

func (p *CommandPlan[Q]) commandIndex() map[string]int {
	index := make(map[string]int, len(p.cap.Commands))
	for event, cmd := range p.cap.Commands {
		index[cmd] = event
	}
	return index
}

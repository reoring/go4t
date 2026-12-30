package conformance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Validate checks a complete, ordered transition cover and its independently
// supplied SHA-256 pin. Only the producer can replay the underlying model.
func (s *Suite) Validate(pin string) error {
	if s == nil || !validSHA256(pin) || s.Digest != pin {
		return errors.New("missing or mismatched suite pin")
	}
	if s.Version != 1 || !validIdentity(s.Identity) || eventIndex(s.Alphabet) == nil {
		return errors.New("invalid suite version, identity or alphabet")
	}
	if err := s.cover(func(i int, parents []access, end access) bool {
		path := s.Paths[i]
		if path == nil || len(path) != end.depth {
			return false
		}
		for end.depth > 0 {
			if path[end.depth-1] != s.Alphabet[end.event] {
				return false
			}
			end = parents[end.from]
		}
		return true
	}); err != nil {
		return err
	}
	if s.digest() != pin {
		return errors.New("suite content does not match pin")
	}
	return nil
}

func (s Suite) digest() string {
	s.Digest = ""
	data, _ := json.Marshal(s) // Only strings, integers and acyclic containers.
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// A predecessor in the first-discovery BFS tree, or the final non-tree
// transition of a trace. The zero value denotes the empty reset path.
type access struct{ from, event, depth int }

// cover derives the denominator and the exact trace order from the rows.
// Every tree edge is on the way to a non-tree edge or to a terminal row.
// Retain one predecessor per state, not a copy of every access path.
func (s *Suite) cover(visit func(int, []access, access) bool) error {
	if len(s.Rows) == 0 {
		return errors.New("missing initial state")
	}
	parents := make([]access, 1, len(s.Rows))
	counts := Counts{States: len(s.Rows)}
	trace := func(end access) bool {
		if counts.Traces >= len(s.Paths) || end.depth > math.MaxInt-counts.Steps || !visit(counts.Traces, parents, end) {
			return false
		}
		counts.Traces++
		counts.Steps += end.depth
		return true
	}
	for from, row := range s.Rows {
		if from >= len(parents) || row.Edges == nil || !validProjection(row.State, s.Rows[0].State) {
			return errors.New("unreachable or invalid suite row")
		}
		if len(row.Edges) == 0 && !trace(parents[from]) {
			return errors.New("missing or inconsistent terminal trace")
		}
		previous := -1
		for _, edge := range row.Edges {
			if edge.Event <= previous || edge.Event >= len(s.Alphabet) || edge.To < 0 || edge.To >= len(s.Rows) || edge.To > len(parents) || !validMarks(edge.Marks) {
				return errors.New("invalid or unordered suite edge")
			}
			previous = edge.Event
			counts.Transitions++
			if edge.To == from {
				counts.SelfLoops++
			}
			end := access{from, edge.Event, parents[from].depth + 1}
			if edge.To == len(parents) {
				parents = append(parents, end)
			} else if !trace(end) {
				return errors.New("missing or inconsistent transition trace")
			}
		}
	}
	if counts != s.Counts || counts.Traces != len(s.Paths) {
		return errors.New("incorrect suite coverage counts")
	}
	return nil
}

func eventIndex(events []string) map[string]int {
	if len(events) == 0 {
		return nil
	}
	index := make(map[string]int, len(events))
	for i, name := range events {
		if _, ok := index[name]; ok || !utf8.ValidString(name) || strings.TrimSpace(name) == "" {
			return nil
		}
		index[name] = i
	}
	return index
}

func validProjection(fields, schema Fields) bool {
	if len(fields) == 0 || len(fields) != len(schema) {
		return false
	}
	for key, value := range fields {
		if _, ok := schema[key]; !ok || strings.TrimSpace(key) == "" || !utf8.ValidString(key) || !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

func validMarks(marks []Mark) bool {
	for _, mark := range marks {
		if !IsValidMark(mark) || !utf8.ValidString(mark.Name) || !utf8.ValidString(mark.Target) || !utf8.ValidString(mark.Stage) || !utf8.ValidString(mark.Value) {
			return false
		}
	}
	return true
}

func validSHA256(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Match contract.ValidBuild without importing internal code into the driver.
func validIdentity(id Identity) bool {
	if !utf8.ValidString(id.Name) || strings.TrimSpace(id.Name) == "" || !validSHA256(id.Subject) || id.Contract != "" && !validSHA256(id.Contract) {
		return false
	}
	if id.Tool == "" || !utf8.ValidString(id.Tool) || strings.IndexFunc(id.Tool, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return false
	}
	name := strings.ToLower(id.Tool)
	switch name {
	case "head", "@", "main", "master", "trunk", "develop", "tip", "latest":
		return false
	}
	return !strings.HasPrefix(name, "refs/heads/") && !strings.HasPrefix(name, "refs/remotes/") &&
		!strings.HasPrefix(name, "origin/") && !strings.HasSuffix(name, ":latest")
}

// Package contract binds verification results to opt-in, external evidence.
// Assumptions are reporting requirements, never inputs to a proof or search.
package contract

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"

	"github.com/reoring/go4t/verify"
)

const Version = 1

type Spec struct {
	Version     int          `json:"version"`
	Target      string       `json:"target"`
	Projection  []Projection `json:"projection,omitempty"`
	Assumptions []Assumption `json:"assumptions,omitempty"`
}

type Projection struct {
	ID       string `json:"id"`
	Stage    string `json:"stage"`
	Fact     string `json:"fact,omitempty"`
	Expect   string `json:"expect,omitempty"`
	Preserve string `json:"preserve,omitempty"`
}

type Pins struct {
	Test  string `json:"test"`
	Build string `json:"build"`
	Scope string `json:"scope"`
}

type Assumption struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
	Stage     string `json:"stage,omitempty"`
	Event     string `json:"event,omitempty"`
	Evidence  *Pins  `json:"evidence,omitempty"`
}

type Receipt struct {
	Version int `json:"version"`
	Pins
	SubjectSHA256  string `json:"subject_sha256"`
	ContractSHA256 string `json:"contract_sha256"`
	Assumption     string `json:"assumption"`
	Outcome        string `json:"outcome"`
	Artifact       string `json:"artifact"`
	ArtifactSHA256 string `json:"artifact_sha256"`
}

// Input contains validated data, never paths to execute.
type Input struct {
	Spec
	Digest   string
	Receipts []Receipt
}

type Dependency struct {
	Assumption
	Status   string    `json:"status"`
	Receipts []Receipt `json:"receipts,omitempty"`
	Stale    []Receipt `json:"stale,omitempty"`
}

type ProjectionResult struct {
	ID    string `json:"id"`
	Stage string `json:"stage"`
	verify.Report
	True  uint64          `json:"true"`
	False uint64          `json:"false"`
	Row   map[string]bool `json:"row,omitempty"`
	Paths []string        `json:"paths,omitempty"`
}

const (
	Ready   = "READY"
	Blocked = "BLOCKED"
)

// Trace is present only for attributed model failures. Events is never
// omitted: an empty list identifies a violation in the initial state.
type Trace struct {
	Mode     string   `json:"mode"` // search or replay
	Alphabet []string `json:"alphabet"`
	Events   []string `json:"events"`
	SHA256   string   `json:"sha256"`
}

type Report struct {
	Version        int                `json:"version"`
	Target         string             `json:"target"`
	Tool           string             `json:"tool"`
	Scope          string             `json:"scope"` // native or explore
	SubjectSHA256  string             `json:"subject_sha256"`
	ContractSHA256 string             `json:"contract_sha256"`
	Projection     []ProjectionResult `json:"projection,omitempty"`
	Dependencies   []Dependency       `json:"dependencies,omitempty"`
	Gate           string             `json:"gate"`
	Reasons        []string           `json:"reasons,omitempty"`
	Trace          *Trace             `json:"trace,omitempty"`
}

// NewReport is blocked until the engine and all required checks finish.
func NewReport(in *Input, tool, scope string) *Report {
	return &Report{
		Version: Version, Tool: tool, Target: in.Target, Scope: scope,
		ContractSHA256: in.Digest, Gate: Blocked,
	}
}

type ModelReport struct {
	verify.Report
	Contract *Report `json:"contract,omitempty"`
}

// Fingerprint length-prefixes each component. TraceDigest separates the
// alphabet from the path with an empty, otherwise invalid event name.
func Fingerprint(parts ...string) string {
	h := sha256.New()
	var n [8]byte
	for _, s := range parts {
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TraceDigest(r *Report, alphabet, events []string) string {
	parts := []string{"go4t-trace-v1", r.SubjectSHA256, r.ContractSHA256, r.Target}
	parts = append(parts, alphabet...)
	parts = append(parts, "") // empty names are invalid
	return Fingerprint(append(parts, events...)...)
}

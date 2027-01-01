// Package scalarbundle binds a checked scalar program to its original input.
// The CLI owns filesystem access; no paths or commands come from a report.
package scalarbundle

const (
	Version      = 2
	Profile      = "scalar"
	SourceDir    = "source"
	SpecFile     = "derived.spec.gt"
	EvidenceFile = "evidence.smt2"
	ReportFile   = "report.json"
	MaxFileSize  = 64 << 20
)

// Files is one snapshot. A nil Spec means no equivalent pointwise definition
// was emitted. An empty but present file is not an omitted one.
type Files struct {
	Source, IR, Spec, Evidence, Report []byte
}

func SourceFile(name string) string { return SourceDir + "/" + name + ".gt" }
func IRFile(name string) string     { return name + ".ir.json" }

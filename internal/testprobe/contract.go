// Package testprobe executes instrumented tests in a trusted local Go package.
package testprobe

// Package contains the active internal test sources selected by the Go tool.
type Package struct {
	Dir, Name string
	Files     []string
}

// Report contains only public evidence, never the output of the target tests.
type Report struct {
	Verdict  string `json:"verdict"`
	Reason   string `json:"reason,omitempty"`
	Evidence any    `json:"evidence,omitempty"`
}

type Result struct {
	Passed bool
	Output []byte
}

// Run runs the compiled tests with a -test.run pattern and extra environment.
type Run func(pattern string, env ...string) (Result, error)

// Build compiles a private Go overlay. Keys are absolute paths in Package.Dir.
type Build func(replacements map[string][]byte) (Run, error)

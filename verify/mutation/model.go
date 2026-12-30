package mutation

// Cover is about observed detections in a declared corpus only. Minimum is
// true only for a complete matrix and a certified minimum full cover.
type Cover struct {
	Properties []string `json:"properties"`
	Uncovered  []string `json:"uncovered"`
	Complete   bool     `json:"complete"`
	Minimum    bool     `json:"minimum"`
	Bounded    bool     `json:"bounded"`
	Work       int      `json:"work"`
}

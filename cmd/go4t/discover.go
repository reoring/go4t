package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/discovery"
	v "github.com/reoring/go4t/verify/discovery"
)

func runDiscover(f *flag.FlagSet, args []string) error {
	req := discovery.Request{Limits: v.DefaultLimits()}
	var check, baseline, require, proof, diagnostics string
	f.StringVar(&req.Allowed, "allowed", "", "optional transition permission")
	f.StringVar(&req.Family, "family", "all", "all, conservation, affine, guarded, modular or balance")
	f.BoolVar(&req.Exceptions, "find-exceptions", false, "look for isolated deviations from conservation")
	f.BoolVar(&req.Repairs, "suggest-repairs", false, "propose unit adjustments without editing the model")
	f.StringVar(&check, "check", "", "recheck proof directory")
	f.StringVar(&baseline, "baseline", "", "compare with a previously checked package")
	f.StringVar(&require, "require", "", "require a reviewed selection JSON")
	f.StringVar(&proof, "emit-proof", "", "new proof directory")
	f.StringVar(&diagnostics, "emit-discovery", "", "new search diagnostics directory")
	l := &req.Limits
	f.IntVar(&l.Candidates, "candidate-limit", l.Candidates, "candidate observations")
	f.IntVar(&l.Proofs, "proof-limit", l.Proofs, "proof attempts")
	f.IntVar(&l.Guards, "guard-limit", l.Guards, "guard combinations")
	f.IntVar(&l.Terms, "max-terms", l.Terms, "enumerated coefficients per observation")
	f.IntVar(&l.Bound, "coefficient-bound", l.Bound, "enumerated coefficient magnitude")
	f.IntVar(&l.Steps, "replay-steps", l.Steps, "replay steps")
	f.DurationVar(&l.Timeout, "timeout", l.Timeout, "overall deadline")
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("discover: %w", err)
	}
	if f.NArg() != 1 {
		return errors.New(usage)
	}
	if !slices.Contains([]string{"all", v.Conservation, v.Affine, v.Guarded, v.Modular, v.Balance}, req.Family) {
		return errors.New("discover: invalid family")
	}
	if l.Candidates < 1 || l.Proofs < 1 || l.Guards < 1 || l.Terms < 1 || l.Terms > 64 || l.Bound < 1 || l.Bound > 1<<20 || l.Steps < 1 || l.Timeout <= 0 {
		return errors.New("discover: expected positive limits, max-terms <= 64 and coefficient-bound <= 1048576")
	}
	var invalid string
	f.Visit(func(x *flag.Flag) {
		if x.Value.String() == "" || x.Name == "allowed" && !validName(req.Allowed) {
			invalid = x.Name
		}
		if check != "" && x.Name != "check" && x.Name != "allowed" && x.Name != "timeout" {
			invalid = x.Name
		}
		if require != "" && (x.Name == "family" || x.Name == "find-exceptions" || x.Name == "emit-proof") {
			invalid = x.Name
		}
	})
	if invalid != "" {
		return fmt.Errorf("discover: invalid or incompatible --%s", invalid)
	}
	if baseline != "" && (require != "" || proof != "" || req.Exceptions) || req.Repairs && baseline == "" {
		return errors.New("discover: incompatible mode or output; --suggest-repairs needs --baseline")
	}
	input := f.Arg(0)
	for _, dir := range []string{proof, diagnostics} {
		if dir == "" {
			continue
		}
		if err := reviewDestination("discover", input, dir); err != nil {
			return err
		}
		if baseline != "" {
			if err := reviewDestination("discover", baseline, dir); err != nil {
				return err
			}
		}
	}
	if proof != "" && diagnostics != "" {
		for _, pair := range [][2]string{{proof, diagnostics}, {diagnostics, proof}} {
			x, err := filepath.Abs(pair[0])
			if err != nil {
				return err
			}
			y, err := filepath.Abs(pair[1])
			if err != nil {
				return err
			}
			if rel, err := filepath.Rel(x, y); err == nil && filepath.IsLocal(rel) {
				return errors.New("discover: separate proof and diagnostic directories required")
			}
		}
	}
	var err error
	req.Files, err = modelFiles(input)
	if err != nil {
		return err
	}
	req.Tool, err = bindingBinaryIdentity()
	if err != nil {
		return err
	}
	switch {
	case check != "":
		req.Check, err = readLawBundle(check)
	case baseline != "":
		req.Baseline, err = readLawBundle(baseline)
	case require != "":
		var b []byte
		if b, err = readLawFile(require); err == nil {
			req.Require = new(v.Selection)
			err = contract.DecodeStrict(b, req.Require)
			if err == nil {
				// Require every value, including zero ordinals and levels. Whitespace
				// and property order in a human-maintained contract do not matter.
				expected, _ := json.Marshal(req.Require)
				if !bytes.Equal(normalizeLawJSON(b), normalizeLawJSON(expected)) {
					err = errors.New("incomplete or noncanonical required law selection")
				}
			}
		}
	}
	if err != nil {
		return fmt.Errorf("discover: %w", err)
	}
	report, err := discovery.Run(context.Background(), req)
	if err != nil {
		return diagnostic(input, err)
	}
	recheck := func() error { return recheckModel(input, req.Files) }
	if err := recheck(); err != nil {
		return err
	}
	if diagnostics != "" {
		files := map[string][]byte{}
		for name, x := range report.Diagnostics() {
			b, err := json.Marshal(x)
			if err != nil {
				return err
			}
			files[name+".json"] = append(b, '\n')
		}
		if err := publishReview("discover", diagnostics, files, recheck); err != nil {
			return err
		}
	}
	if b := report.Bundle; proof != "" && report.Success() && b != nil {
		files := maps.Clone(b.Files)
		files[b.Evidence.ProofFile] = b.Source
		data, err := json.Marshal(b.Evidence)
		if err != nil {
			return err
		}
		files["evidence.json"] = append(data, '\n')
		if err := publishReview("discover", proof, files, recheck); err != nil {
			return err
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	if !report.Success() {
		fmt.Fprintf(os.Stderr, "%s: discover: %s %s\n", input, report.Verdict, report.Reason)
		return exitStatus(1)
	}
	return nil
}

func normalizeLawJSON(data []byte) []byte {
	var x any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if dec.Decode(&x) != nil {
		return nil
	}
	b, _ := json.Marshal(x)
	return b
}
func readLawFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return nil, fmt.Errorf("invalid law file %q", path)
	}
	return os.ReadFile(path)
}

// Never compile a review directory as a module. Only the original isolated
// files are compiled, separately from the proof and its checked manifest.
func readLawBundle(dir string) (*discovery.Bundle, error) {
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, errors.New("expected law proof directory")
	}
	manifest, err := readLawFile(filepath.Join(dir, "evidence.json"))
	if err != nil {
		return nil, err
	}
	b := &discovery.Bundle{Files: map[string][]byte{}}
	if err := contract.DecodeStrict(manifest, &b.Evidence); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(b.Evidence)
	if err != nil || !bytes.Equal(manifest, append(canonical, '\n')) {
		return nil, errors.New("invalid canonical law evidence")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, ent := range entries {
		name := ent.Name()
		if name == "evidence.json" {
			continue
		}
		if !strings.HasSuffix(name, ".gt") {
			return nil, fmt.Errorf("unexpected proof entry %q", name)
		}
		data, err := readLawFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if name == b.Evidence.ProofFile {
			b.Source = data
		} else {
			b.Files[name] = data
		}
	}
	if len(b.Files) == 0 || len(b.Source) == 0 {
		return nil, errors.New("missing model or proof")
	}
	return b, nil
}

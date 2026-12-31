package verification

import (
	"errors"
	"slices"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/property"
)

// Validate the same accounting contract on both sides of storage. The driver
// checks concrete tapes and observed IDs separately; a digest proves neither.
func (r CampaignReport) validate() error {
	if err := r.CampaignOptions.Validate(); err != nil {
		return err
	}
	limit := 0
	if r.Guide != "" {
		limit = campaignCorpusLimit
	}
	if r.CorpusLimit != limit || r.ConfirmWork != r.ShrinkWork+r.MaxFindings || r.Probes < 0 || r.Probes > r.ShrinkWork ||
		r.Confirmations < 0 || r.Confirmations > r.ConfirmWork {
		return errors.New("invalid campaign work budgets")
	}
	if r.Regressions < 0 || r.Regressions > maxCampaignFindings || r.Imported < 0 || r.Imported > limit || r.Fresh < 0 || r.Fresh > r.RequestedTrials ||
		r.Trials != r.Regressions+r.Imported+r.Fresh || r.Accepted < 0 || r.Accepted > r.Trials || r.Rejected < 0 || r.Rejected > r.Fresh ||
		r.Unresolved != r.Trials-r.Accepted-r.Rejected || r.Unresolved < 0 || r.Unresolved > 1 || r.Unresolved != 0 && r.Completion != "CANCELED" {
		return errors.New("invalid campaign trial counts")
	}
	// A canceled draw may have been packed just before entering its trial.
	draws := r.Fresh
	if r.Completion == "CANCELED" && draws < r.RequestedTrials {
		draws++
	}
	if len(r.Corpus) > min(limit, r.Accepted, r.Imported+r.Fresh) || r.Mutated < 0 || r.Mutated > draws-(draws+3)/4 || r.Mutated != 0 && len(r.Corpus) == 0 {
		return errors.New("invalid campaign exploration counts")
	}
	if err := r.validateFindings(); err != nil {
		return err
	}
	want := verify.Unknown
	if len(r.Findings) != 0 {
		want = verify.Counterexample
	} else if r.Completion == "COMPLETE" {
		want = verify.Tested
	}
	if r.Verdict != want || !r.validCompletion() {
		return errors.New("invalid campaign verdict or completion")
	}
	return nil
}

func (r CampaignReport) validCompletion() bool {
	n := len(r.Findings) + len(r.Secondary)
	if n == r.MaxFindings && r.Completion != "MAX_FINDINGS" && r.Completion != "CANCELED" {
		return false
	}
	switch r.Completion {
	case "COMPLETE":
		return r.Fresh == r.RequestedTrials && r.Accepted > 0 && (n == 0 || r.Policy == "all")
	case "NO_ACCEPTED":
		return r.Fresh == r.RequestedTrials && r.Accepted == 0 && n == 0
	case "FIRST_FAILURE":
		return r.Policy == "first" && n > 0
	case "MAX_FINDINGS":
		return n == r.MaxFindings
	case "CONFIRM_BUDGET":
		return r.Confirmations == r.ConfirmWork
	case "SHRINK_BUDGET":
		return n > 0 && r.Probes > 0 && r.Probes == r.ShrinkWork
	case "CANCELED":
		return true
	}
	return false
}

func (r CampaignReport) validateFindings() error {
	if len(r.Findings)+len(r.Secondary) > r.MaxFindings || len(r.Findings) > 0 && r.Confirmations == 0 ||
		r.Completion != "CANCELED" && r.Confirmations > len(r.Findings)+r.Probes ||
		len(r.Findings) == 0 && (len(r.Secondary) != 0 || r.Probes != 0 || r.Completion != "CANCELED" && (r.Regressions != 0 || r.Confirmations != 0)) {
		return errors.New("invalid campaign finding counts")
	}
	seen := make(map[string]bool)
	for group, findings := range [][]property.Finding{r.Findings, r.Secondary} {
		first := 0
		for _, f := range findings {
			name := f.ID.Property
			want := verify.FailureID{Domain: "property", Property: name, Kind: "PREDICATE_FALSE"}
			if f.ID != want || seen[name] || !slices.Contains(r.Checks, name) || f.FirstSeen < 1 || f.FirstSeen < first || f.FirstSeen > r.Trials-r.Unresolved {
				return errors.New("invalid campaign finding identity or position")
			}
			seen[name], first = true, f.FirstSeen
			if group == 0 {
				if f.Count < 1 || f.Count > min(r.Accepted, r.Trials-r.Unresolved-first+1) || f.Reduced != nil && r.Probes == 0 ||
					r.Policy == "first" && (first != r.Trials || f.Count != 1) {
					return errors.New("invalid measured campaign finding")
				}
			} else if f.Count != 0 || r.Probes == 0 || f.Reduced != nil {
				return errors.New("invalid secondary campaign finding")
			}
		}
	}
	return nil
}

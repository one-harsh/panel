package gate

import "github.com/one-harsh/panel/internal/review"

// Decide computes a review's verdict. Rules decide the verdict: the result is
// a function of the findings, the risk flags and the coverage, and of nothing
// else.
func Decide(findings []review.Finding, risks []review.RiskFlag, coverage review.Coverage) review.Verdict {
	openBlocking, openAny := false, false
	for _, finding := range findings {
		if finding.Closure != nil {
			continue
		}
		openAny = true
		if finding.Severity == review.SeverityBlocking {
			openBlocking = true
		}
	}

	var holds []review.Outcome
	if openBlocking {
		holds = append(holds, review.OutcomeBlocked)
	}
	if len(risks) > 0 {
		holds = append(holds, review.OutcomeNeedsPerson)
	}
	if len(coverage.Shortfalls) > 0 {
		holds = append(holds, review.OutcomeIncomplete)
	}

	// Nothing is silently lost: a review that is blocked, needs a person or
	// fell short is never also reported as approvable in either form, even
	// when its open findings alone would read that way.
	if len(holds) == 0 {
		if openAny {
			holds = append(holds, review.OutcomeApprovableWithAdvisories)
		} else {
			holds = append(holds, review.OutcomeApprovableClean)
		}
	}

	return review.Verdict{Outcome: holds[0], Holds: holds}
}

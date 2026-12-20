package gate

import (
	"slices"

	"github.com/one-harsh/panel/internal/review"
)

// A type, so the Convener depends on what decides a verdict, not on this
// package, and its own tests can stand in for it.
type Gate struct{}

func (Gate) Decide(findings []review.Finding, risks []review.RiskFlag, coverage review.Coverage) review.Verdict {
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

	rulesBlock := slices.ContainsFunc(risks, Blocks)

	var holds []review.Outcome
	if openBlocking || rulesBlock {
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

// Rules decide the verdict, and whoever says why a review is blocked asks
// here, so what blocks it and what is shown with it cannot drift apart.
func Blocks(risk review.RiskFlag) bool {
	return risk.Source == review.RiskFromRules && risk.Category == review.RulesUnreadable
}

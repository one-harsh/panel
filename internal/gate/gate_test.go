package gate

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/internal/review"
)

func open(severity review.Severity) review.Finding {
	return review.Finding{ID: review.FindingID("open-" + string(severity)), Severity: severity}
}

func closed(severity review.Severity, cause review.ClosureCause) review.Finding {
	return review.Finding{
		ID:       review.FindingID(fmt.Sprintf("closed-%s-%s", severity, cause)),
		Severity: severity,
		Closure:  &review.Closure{Cause: cause},
	}
}

var (
	aRisk      = review.RiskFlag{Source: review.RiskFromRules, Category: "repository_rules", Reason: "the change edits the repository rules"}
	aShortfall = review.Shortfall{Partition: "p1", Lens: review.LensSecurity, Reason: "budget exhausted"}
)

// Every combination of the four conditions the verdict is computed from.
func TestDecide_EveryCombination(t *testing.T) {
	type want struct {
		outcome review.Outcome
		holds   []review.Outcome
	}
	blocked, person, incomplete := review.OutcomeBlocked, review.OutcomeNeedsPerson, review.OutcomeIncomplete
	withAdvisories, clean := review.OutcomeApprovableWithAdvisories, review.OutcomeApprovableClean

	cases := []struct {
		blocking, advisory, risk, short bool
		want                            want
	}{
		{false, false, false, false, want{clean, []review.Outcome{clean}}},
		{false, true, false, false, want{withAdvisories, []review.Outcome{withAdvisories}}},
		{true, false, false, false, want{blocked, []review.Outcome{blocked}}},
		{true, true, false, false, want{blocked, []review.Outcome{blocked}}},

		{false, false, true, false, want{person, []review.Outcome{person}}},
		{false, true, true, false, want{person, []review.Outcome{person}}},
		{true, false, true, false, want{blocked, []review.Outcome{blocked, person}}},
		{true, true, true, false, want{blocked, []review.Outcome{blocked, person}}},

		{false, false, false, true, want{incomplete, []review.Outcome{incomplete}}},
		{false, true, false, true, want{incomplete, []review.Outcome{incomplete}}},
		{true, false, false, true, want{blocked, []review.Outcome{blocked, incomplete}}},
		{true, true, false, true, want{blocked, []review.Outcome{blocked, incomplete}}},

		{false, false, true, true, want{person, []review.Outcome{person, incomplete}}},
		{false, true, true, true, want{person, []review.Outcome{person, incomplete}}},
		{true, false, true, true, want{blocked, []review.Outcome{blocked, person, incomplete}}},
		{true, true, true, true, want{blocked, []review.Outcome{blocked, person, incomplete}}},
	}

	for _, tc := range cases {
		name := fmt.Sprintf("blocking=%t advisory=%t risk=%t short=%t", tc.blocking, tc.advisory, tc.risk, tc.short)
		t.Run(name, func(t *testing.T) {
			var findings []review.Finding
			if tc.blocking {
				findings = append(findings, open(review.SeverityBlocking))
			}
			if tc.advisory {
				findings = append(findings, open(review.SeverityAdvisory))
			}
			var risks []review.RiskFlag
			if tc.risk {
				risks = append(risks, aRisk)
			}
			var coverage review.Coverage
			if tc.short {
				coverage.Shortfalls = append(coverage.Shortfalls, aShortfall)
			}

			verdict := Decide(findings, risks, coverage)

			assert.Equal(t, tc.want.outcome, verdict.Outcome)
			assert.Equal(t, tc.want.holds, verdict.Holds)
		})
	}
}

// A closed finding never counts, whatever closed it — including a blocking
// finding the author accepted.
func TestDecide_ClosedFindingsDoNotCount(t *testing.T) {
	causes := []review.ClosureCause{
		review.ClosureFixed,
		review.ClosureWithdrawn,
		review.ClosureAccepted,
		review.ClosureResolvedByPerson,
	}
	for _, severity := range []review.Severity{review.SeverityBlocking, review.SeverityAdvisory} {
		for _, cause := range causes {
			t.Run(fmt.Sprintf("%s/%s", severity, cause), func(t *testing.T) {
				verdict := Decide([]review.Finding{closed(severity, cause)}, nil, review.Coverage{})

				assert.Equal(t, review.OutcomeApprovableClean, verdict.Outcome)
				assert.Equal(t, []review.Outcome{review.OutcomeApprovableClean}, verdict.Holds)
			})
		}
	}
}

func TestDecide_ClosedBlockingBesideOpenAdvisoryIsApprovable(t *testing.T) {
	findings := []review.Finding{
		closed(review.SeverityBlocking, review.ClosureAccepted),
		open(review.SeverityAdvisory),
	}

	verdict := Decide(findings, nil, review.Coverage{})

	assert.Equal(t, review.OutcomeApprovableWithAdvisories, verdict.Outcome)
}

// The outcome is always the first entry of what holds, and a shortfall is
// never reported alongside approvable in either form.
func TestDecide_OutcomeLeadsAndShortfallIsNeverApprovable(t *testing.T) {
	for _, blocking := range []bool{false, true} {
		for _, advisory := range []bool{false, true} {
			for _, risk := range []bool{false, true} {
				var findings []review.Finding
				if blocking {
					findings = append(findings, open(review.SeverityBlocking))
				}
				if advisory {
					findings = append(findings, open(review.SeverityAdvisory))
				}
				var risks []review.RiskFlag
				if risk {
					risks = append(risks, aRisk)
				}

				verdict := Decide(findings, risks, review.Coverage{Shortfalls: []review.Shortfall{aShortfall}})

				assert.Equal(t, verdict.Holds[0], verdict.Outcome)
				assert.Contains(t, verdict.Holds, review.OutcomeIncomplete)
				assert.NotContains(t, verdict.Holds, review.OutcomeApprovableWithAdvisories)
				assert.NotContains(t, verdict.Holds, review.OutcomeApprovableClean)
			}
		}
	}
}

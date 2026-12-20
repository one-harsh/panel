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

			verdict := Gate{}.Decide(findings, risks, coverage)

			assert.Equal(t, tc.want.outcome, verdict.Outcome)
			assert.Equal(t, tc.want.holds, verdict.Holds)
		})
	}
}

func TestDecide_RulesTheChangeLeavesUnreadableBlockItWithoutABlockingFinding(t *testing.T) {
	unreadable := review.RiskFlag{Source: review.RiskFromRules, Category: review.RulesUnreadable, Reason: ".panel.yaml does not parse at the change's head"}
	blocked, person, incomplete := review.OutcomeBlocked, review.OutcomeNeedsPerson, review.OutcomeIncomplete
	for name, tc := range map[string]struct {
		findings []review.Finding
		risks    []review.RiskFlag
		short    bool
		want     []review.Outcome
	}{
		"alone":                       {risks: []review.RiskFlag{unreadable}, want: []review.Outcome{blocked, person}},
		"beside the change it flags":  {risks: []review.RiskFlag{aRisk, unreadable}, want: []review.Outcome{blocked, person}},
		"with only advisories open":   {findings: []review.Finding{open(review.SeverityAdvisory)}, risks: []review.RiskFlag{unreadable}, want: []review.Outcome{blocked, person}},
		"beside a blocking finding":   {findings: []review.Finding{open(review.SeverityBlocking)}, risks: []review.RiskFlag{unreadable}, want: []review.Outcome{blocked, person}},
		"with coverage short":         {risks: []review.RiskFlag{unreadable}, short: true, want: []review.Outcome{blocked, person, incomplete}},
		"the category from the Scout": {risks: []review.RiskFlag{{Source: review.RiskFromScout, Category: review.RulesUnreadable, Reason: "r"}}, want: []review.Outcome{person}},
	} {
		t.Run(name, func(t *testing.T) {
			var coverage review.Coverage
			if tc.short {
				coverage.Shortfalls = append(coverage.Shortfalls, aShortfall)
			}

			verdict := Gate{}.Decide(tc.findings, tc.risks, coverage)

			assert.Equal(t, tc.want[0], verdict.Outcome)
			assert.Equal(t, tc.want, verdict.Holds)
		})
	}
}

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
				verdict := Gate{}.Decide([]review.Finding{closed(severity, cause)}, nil, review.Coverage{})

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

	verdict := Gate{}.Decide(findings, nil, review.Coverage{})

	assert.Equal(t, review.OutcomeApprovableWithAdvisories, verdict.Outcome)
}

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

				verdict := Gate{}.Decide(findings, risks, review.Coverage{Shortfalls: []review.Shortfall{aShortfall}})

				assert.Equal(t, verdict.Holds[0], verdict.Outcome)
				assert.Contains(t, verdict.Holds, review.OutcomeIncomplete)
				assert.NotContains(t, verdict.Holds, review.OutcomeApprovableWithAdvisories)
				assert.NotContains(t, verdict.Holds, review.OutcomeApprovableClean)
			}
		}
	}
}

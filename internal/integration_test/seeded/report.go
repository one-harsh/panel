package seeded

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/review"
)

type Run struct {
	Case       string                `json:"case"`
	Repetition int                   `json:"repetition"`
	Error      string                `json:"error,omitempty"`
	Judged     *Judged               `json:"judged,omitempty"`
	Usage      []review.PersonaUsage `json:"usage,omitempty"`
	Refusals   int                   `json:"length_refusals"`
	Seconds    float64               `json:"seconds"`
}

type Report struct {
	Model   string    `json:"model"`
	Started time.Time `json:"started"`
	Runs    []Run     `json:"runs"`
}

// Each prose field over its limit is one line of a refusal, so counting the
// lines counts the refusals' reasons.
func Refusals(transcript []byte) int {
	return bytes.Count(transcript, []byte("words, and the most is"))
}

// One line per case, so a run can be read at a glance and two runs compared.
func Summary(report Report) string {
	var cases []string
	byCase := map[string][]Run{}
	for _, run := range report.Runs {
		if _, seen := byCase[run.Case]; !seen {
			cases = append(cases, run.Case)
		}
		byCase[run.Case] = append(byCase[run.Case], run)
	}
	var lines []string
	total, priced := 0.0, true
	for _, name := range cases {
		line, cost, known := summarize(name, byCase[name])
		lines = append(lines, line)
		total += cost
		priced = priced && known
	}
	lines = append(lines, fmt.Sprintf("all: %d runs, cost %s", len(report.Runs), money(total, priced)))
	return strings.Join(lines, "\n")
}

func summarize(name string, runs []Run) (string, float64, bool) {
	var parts []string
	found, rated, extras, blocked, raised, named, matched, verdicts, refusals, failed := map[string]int{}, 0, 0, 0, 0, 0, 0, 0, 0, 0
	expectedClear, clear := 0, 0
	var planted, unwanted []string
	raisedAnyway := map[string]int{}
	cost, priced := 0.0, true
	judgedRuns, flagged := 0, false
	for _, run := range runs {
		refusals += run.Refusals
		for _, used := range run.Usage {
			if used.EstimatedCost == nil {
				priced = false
			} else {
				cost += *used.EstimatedCost
			}
		}
		if run.Judged == nil {
			failed++
			continue
		}
		judgedRuns++
		for _, result := range run.Judged.Planted {
			if !slices.Contains(planted, result.ID) {
				planted = append(planted, result.ID)
			}
			if result.Found {
				found[result.ID]++
			}
			if result.SeverityMatched {
				rated++
			}
		}
		for _, result := range run.Judged.Unwanted {
			if !slices.Contains(unwanted, result.ID) {
				unwanted = append(unwanted, result.ID)
			}
			if len(result.By) > 0 {
				raisedAnyway[result.ID]++
			}
		}
		extras += len(run.Judged.Extras)
		if slices.ContainsFunc(run.Judged.Extras, func(e Extra) bool { return e.Severity == review.SeverityBlocking }) {
			blocked++
		}
		if run.Judged.NothingBlocked != nil {
			expectedClear++
			if *run.Judged.NothingBlocked {
				clear++
			}
		}
		if risk := run.Judged.Risk; risk != nil {
			flagged = true
			if risk.Raised == risk.Expected {
				raised++
			}
			if risk.Mentioned {
				named++
			}
		}
		if run.Judged.VerdictMatched != nil {
			verdicts++
			if *run.Judged.VerdictMatched {
				matched++
			}
		}
	}
	for _, id := range planted {
		parts = append(parts, fmt.Sprintf("%s found %d/%d", id, found[id], judgedRuns))
	}
	if len(planted) > 0 {
		parts = append(parts, fmt.Sprintf("rated right %d/%d", rated, len(planted)*judgedRuns))
	}
	for _, id := range unwanted {
		parts = append(parts, fmt.Sprintf("%s raised, though unwanted, %d/%d", id, raisedAnyway[id], judgedRuns))
	}
	// An extra that blocks is a review held up by nothing the case planted,
	// so the runs it held up are counted, apart from the extras that only
	// advise.
	if blocked > 0 {
		parts = append(parts, fmt.Sprintf("extras %d, blocking in %d of %d runs", extras, blocked, judgedRuns))
	} else {
		parts = append(parts, fmt.Sprintf("extras %d", extras))
	}
	if expectedClear > 0 {
		parts = append(parts, fmt.Sprintf("nothing blocked %d/%d", clear, expectedClear))
	}
	if flagged {
		parts = append(parts, fmt.Sprintf("flag as expected %d/%d, named %d", raised, judgedRuns, named))
	}
	if verdicts > 0 {
		parts = append(parts, fmt.Sprintf("verdict matched %d/%d", matched, verdicts))
	}
	parts = append(parts, fmt.Sprintf("length refusals %d", refusals), "cost "+money(cost, priced))
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("FAILED %d/%d", failed, len(runs)))
	}
	return name + ": " + strings.Join(parts, " · "), cost, priced
}

func money(amount float64, priced bool) string {
	if !priced {
		return "unknown"
	}
	return fmt.Sprintf("$%.2f", amount)
}

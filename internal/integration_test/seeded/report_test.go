package seeded

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/internal/review"
)

func TestRefusals_CountsEachFieldOverItsLimit(t *testing.T) {
	transcript := []byte(`{"text":"the plan is not accepted:\n- intent has 77 words, and the most is 60\n- partition 1's question 3 has 38 words, and the most is 35"}` + "\n")

	assert.Equal(t, 2, Refusals(transcript))
	assert.Zero(t, Refusals([]byte(`{"text":"Accepted."}`)))
}

func TestSummary_OneLinePerCaseThenTheTotal(t *testing.T) {
	cost := 0.25
	found := Judged{Planted: []PlantedResult{{ID: "queue", Found: true, SeverityMatched: true}}, Extras: []Extra{{ID: "x"}, {ID: "y", Severity: review.SeverityBlocking}}}
	missed := Judged{Planted: []PlantedResult{{ID: "queue"}}}
	flagged, matched := true, true
	migration := Judged{Risk: &RiskResult{Expected: true, Raised: true, Mentioned: true}, VerdictMatched: &matched}
	unflagged := Judged{Risk: &RiskResult{Expected: true}, VerdictMatched: &flagged}
	usage := []review.PersonaUsage{{Persona: "scout", EstimatedCost: &cost}}
	yes, no := true, false
	heldUp := Judged{Extras: []Extra{{ID: "b", Severity: review.SeverityBlocking}, {ID: "c", Severity: review.SeverityBlocking}}, NothingBlocked: &no}
	clear := Judged{Extras: []Extra{{ID: "a", Severity: review.SeverityAdvisory}}, NothingBlocked: &yes}

	raised, quiet := Judged{Unwanted: []UnwantedResult{{ID: "entry", By: []string{"a"}}}}, Judged{Unwanted: []UnwantedResult{{ID: "entry"}}}

	summary := Summary(Report{Runs: []Run{
		{Case: "queue", Repetition: 1, Judged: &found, Usage: usage, Refusals: 1},
		{Case: "queue", Repetition: 2, Judged: &missed, Usage: usage},
		{Case: "queue", Repetition: 3, Error: "the Scout did not plan the review", Usage: usage},
		{Case: "migration", Repetition: 1, Judged: &migration, Usage: []review.PersonaUsage{{Persona: "scout"}}},
		{Case: "migration", Repetition: 2, Judged: &unflagged},
		{Case: "reason", Repetition: 1, Judged: &heldUp},
		{Case: "reason", Repetition: 2, Judged: &clear},
		{Case: "reason", Repetition: 3, Judged: &clear},
		{Case: "deferral", Repetition: 1, Judged: &raised},
		{Case: "deferral", Repetition: 2, Judged: &quiet},
	}})

	assert.Equal(t, "queue: queue found 1/2 · rated right 1/2 · extras 2, blocking in 1 of 2 runs · length refusals 1 · cost $0.75 · FAILED 1/3\n"+
		"migration: extras 0 · flag as expected 1/2, named 1 · verdict matched 2/2 · length refusals 0 · cost unknown\n"+
		"reason: extras 4, blocking in 1 of 3 runs · nothing blocked 2/3 · length refusals 0 · cost $0.00\n"+
		"deferral: entry raised, though unwanted, 1/2 · extras 0 · length refusals 0 · cost $0.00\n"+
		"all: 10 runs, cost unknown", summary)
}

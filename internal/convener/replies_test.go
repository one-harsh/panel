package convener

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// Nothing is silently lost: a risk stands, and the review says why it was not
// answered for.
func TestAnswerReplies_WithNothingLeftToSpendTheRisksStandAndTheReviewFallsShort(t *testing.T) {
	carried, again, fresh := scoutRisk("It drops w."), scoutRisk("It opens y."), scoutRisk("It sends mail.")
	carried.ID, again.ID = "r1", "r2"
	said := []review.Reply{{By: "jo", Body: "It is kept."}}
	for name, tc := range map[string]struct {
		spent  int
		until  time.Time
		reason string
	}{
		"no tokens": {spent: 1_000_000, reason: "the budget left nothing for it"},
		"no time":   {until: fixed, reason: "the review ran out of time"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)
			c.now = func() time.Time { return fixed }
			r := afterPlan(review.Plan{}, tc.until)
			r.carriedRisks, r.planned.Risks = []review.RiskFlag{carried}, []review.RiskFlag{again, fresh}
			r.riskReplies = map[review.RiskID][]review.Reply{"r1": said, "r2": said}
			r.used = []spent{{result: persona.Result{}}}
			r.used[0].result.Usage.InputTokens = tc.spent

			require.NoError(t, c.answerReplies(t.Context(), r))

			assert.Equal(t, 2, r.risksReplied, "a risk with no reply is not counted")
			assert.Equal(t, []review.RiskFlag{carried}, r.carriedRisks)
			assert.Equal(t, []review.RiskFlag{again, fresh}, r.planned.Risks)
			assert.Equal(t, []review.Shortfall{{Reason: "replies on risks were not answered, so the risks stay open: " + tc.reason}}, r.shortfalls)
		})
	}
}

func TestAnswerReplies_ACommentOnTheChangeBearsOnlyOnARiskRaisedEarlier(t *testing.T) {
	carried, again, fresh := scoutRisk("It drops w."), scoutRisk("It opens y."), scoutRisk("It sends mail.")
	carried.ID, again.ID, fresh.ID = "r1", "r2", "r3"
	for name, tc := range map[string]struct {
		comments []review.Reply
		put      int
	}{
		"a comment":                  {[]review.Reply{{By: "jo", Body: "It is kept."}}, 2},
		"a comment too long to show": {[]review.Reply{{By: "jo", Body: strings.Repeat("x", 9<<10)}}, 0},
		"no comment":                 {nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1)
			r := afterPlan(review.Plan{}, time.Time{})
			r.earlierRisks = []review.RiskFlag{carried, again}
			r.carriedRisks, r.planned.Risks = []review.RiskFlag{carried}, []review.RiskFlag{again, fresh}
			r.comments = tc.comments

			require.NoError(t, c.answerReplies(t.Context(), r))

			assert.Equal(t, tc.put, r.risksReplied)
		})
	}
}

func TestSettle_ARiskThatHoldsWithNoReplyOnItsThreadIsNotAnsweredThere(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)
	r := afterPlan(review.Plan{}, time.Time{})
	r.carriedRisks = []review.RiskFlag{{ID: "r1"}}

	c.settle(t.Context(), r, map[review.RiskID]declare.RiskAnswer{"r1": {Result: review.RecheckHolds, Reason: "Nothing keeps it."}})

	assert.Equal(t, []review.RiskFlag{{ID: "r1"}}, r.carriedRisks)
}

func TestSettle_OnlyTheLastReplyThatCountsIsAnsweredAndOnlyOnce(t *testing.T) {
	first, again, other := review.Reply{By: "ann", ByAuthor: true, Body: "It is kept."}, review.Reply{By: "ann", ByAuthor: true, Body: "It is kept."}, review.Reply{By: "jo", Body: "It is kept."}
	name := func(replies ...review.Reply) string { return nameOfLast(replies) }
	for title, tc := range map[string]struct {
		replies  []review.Reply
		answered []string
		to       string
	}{
		"never answered":                  {replies: []review.Reply{first}, to: name(first)},
		"answered":                        {replies: []review.Reply{first}, answered: []string{name(first)}},
		"the same said again since":       {replies: []review.Reply{first, again}, answered: []string{name(first)}, to: name(first, again)},
		"the same said by another since":  {replies: []review.Reply{first, other}, answered: []string{name(first)}, to: name(other)},
		"answered, and an earlier is not": {replies: []review.Reply{first, other}, answered: []string{name(other)}},
	} {
		t.Run(title, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)
			r := afterPlan(review.Plan{}, time.Time{})
			r.request.Threads = []Thread{{Finding: "f1"}, {Risk: "r1", Answered: tc.answered}, {Risk: "r1"}}
			r.riskReplies = map[review.RiskID][]review.Reply{"r1": tc.replies}
			r.carriedRisks = []review.RiskFlag{{ID: "r1"}, {ID: "r2"}}

			c.settle(t.Context(), r, map[review.RiskID]declare.RiskAnswer{"r1": {Result: review.RecheckHolds, Reason: "Nothing keeps it."}})

			want := []review.RiskFlag{{ID: "r1"}, {ID: "r2"}}
			if tc.to != "" {
				want[0].Answer = &review.Answer{To: tc.to, Reason: "Nothing keeps it."}
			}
			assert.Equal(t, want, r.carriedRisks)
		})
	}
}

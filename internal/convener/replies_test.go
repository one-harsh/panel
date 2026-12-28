package convener

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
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

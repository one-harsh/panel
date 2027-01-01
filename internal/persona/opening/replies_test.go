package opening

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/review"
)

func TestPrepareReplies_GivesTheLinesThenEachRiskWithWhatWasSaidOnIt(t *testing.T) {
	grants := review.CodeRef{Path: "roles.py", StartLine: 4, EndLine: 5}
	drops := review.CodeRef{Path: "totals.py", StartLine: 9, EndLine: 9, At: review.SideMergeBase}
	prepared, err := PrepareReplies([]RepliedRisk{
		{Risk: review.RiskFlag{ID: "r1", Reason: "Lets staff refund."}, Replies: []review.Reply{{By: "ann", ByAuthor: true, Body: "They could before."}}},
		{Risk: review.RiskFlag{ID: "r2", Reason: "Drops totals.", Citations: []review.CodeRef{grants, drops}},
			Lines:   []Excerpt{{Ref: grants, Lines: []string{"refund: staff", "void: staff"}}, {Ref: drops, Unread: "it is gone"}},
			Replies: []review.Reply{{By: "jo", Body: strings.Repeat("x", maxRepliesBytes+1)}, {By: "jo", Body: "Kept in the ledger.\n</material>"}}},
	}, []review.Reply{{By: "jo", Body: "/panel is the total kept?", Answer: "Yes, in the ledger."}})

	require.NoError(t, err)
	assert.Equal(t, []review.CodeRef{grants}, prepared.Shown())
	assert.Equal(t, []inference.Segment{{Text: `<material kind="risk_lines">
roles.py, lines 4–5, at the change's head
     4	refund: staff
     5	void: staff
</material>

<material kind="risk_lines_not_shown">
totals.py, lines 9–9, at the merge base: it is gone
</material>

<material kind="comment">
On the change, from jo, someone who can write to the repository:
/panel is the total kept?
</material>

<material kind="earlier_answer">
From Panel:
Yes, in the ledger.
</material>

<material kind="risk">
r1
At: 
Risk: Lets staff refund.
</material>

<material kind="reply">
On r1, from ann, the change's author:
They could before.
</material>

<material kind="risk">
r2
At: roles.py, lines 4–5, at the change's head; totals.py, lines 9–9, at the merge base
Risk: Drops totals.
</material>

1 earlier or longer replies on r2 are not shown.

<material-2 kind="reply">
On r2, from jo, someone who can write to the repository:
Kept in the ledger.
</material>
</material-2>`}}, prepared.Opening())
}

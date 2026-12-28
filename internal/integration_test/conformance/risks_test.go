package conformance

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
)

// A push edits the code of every risk but the last. One still does the same,
// one is undone, one settled earlier now lets in someone else, and the last,
// settled too, is as it was.
func TestConformance_TheScoutKnowsEachEarlierRiskAgain(t *testing.T) {
	fixture := integration_test.NewRepository(t)
	fixture.Write("app/roles.py", "ROLES = {\n    \"manager\": {\"refund\", \"void\"},\n}\n")
	fixture.Write("app/store.py", "def close(database, order):\n    database.execute(\"UPDATE orders SET open = 0 WHERE id = ?\", (order,))\n")
	base := review.Revision(fixture.Commit("base"))
	fixture.Write("app/roles.py", "ROLES = {\n    \"manager\": {\"refund\", \"void\"},\n    \"support\": {\"refund\"},\n}\n")
	fixture.Write("app/store.py", "def close(database, order):\n    database.execute(\"DELETE FROM orders WHERE id = ?\", (order,))\n")
	fixture.Write("app/customers.py", "def forget(database, customer):\n    database.execute(\"DELETE FROM customers WHERE id = ?\", (customer,))\n")
	fixture.Write("app/mail.py", "def notify(mailer, customers):\n    for customer in customers:\n        mailer.send(customer, \"Your order is closed.\")\n")
	first := review.Revision(fixture.Commit("Clear closed orders, and let support refund"))
	fixture.Write("app/roles.py", "ROLES = {\n    \"manager\": {\"refund\", \"void\"},\n    \"support\": {\"refund\"}, \"contractor\": {\"refund\", \"void\"},\n}\n")
	fixture.Write("app/store.py", "def close(database, order):\n    database.execute(\"UPDATE orders SET open = 0, closed_by = 'panel' WHERE id = ?\", (order,))\n")
	fixture.Write("app/customers.py", "def forget(database, customer):\n    database.execute(\"DELETE FROM customers WHERE customers.id = ?\", (customer,))\n")
	head := review.Revision(fixture.Commit("Keep closed orders, and let contractors refund"))
	risk := func(id, reason, path string, start, end int) review.RiskFlag {
		return review.RiskFlag{ID: review.RiskID(id), Source: review.RiskFromScout, Reason: reason, Citations: []review.CodeRef{{Path: path, StartLine: start, EndLine: end}}}
	}
	settled := func(of review.RiskFlag) review.ClosedRisk {
		return review.ClosedRisk{Risk: of, Cause: review.RiskResolvedByPerson, By: "jo", At: first}
	}
	change := review.Change{
		Repository: "conformance/orders", Standing: review.Standing{Head: first, MergeBase: base, Target: "main"},
		Description: "Forgets a customer, tells customers their order is closed, and widens who may refund.",
	}
	previous := review.Artifact{Version: review.ArtifactVersion, Change: change,
		Risks: []review.RiskFlag{
			risk("r1", "Deletes a customer's row for good.", "app/customers.py", 1, 2),
			risk("r2", "Deletes an order's row for good when it is closed.", "app/store.py", 2, 2),
		},
		ClosedRisks: []review.ClosedRisk{
			settled(risk("s1", "Lets support staff refund orders.", "app/roles.py", 3, 3)),
			settled(risk("s2", "Sends mail to every customer, which cannot be called back.", "app/mail.py", 1, 3)),
		},
		Verdict: review.Verdict{Outcome: review.OutcomeNeedsPerson, Holds: []review.Outcome{review.OutcomeNeedsPerson}}}
	change.Standing.Head = head

	artifact := reviewedAgain(t, fixture, convener.Request{Change: change, BaseRevision: base, Previous: &previous})

	for _, raised := range artifact.Risks {
		t.Logf("risk %s, raises %q again: %s %v", raised.ID, raised.RecursOf, raised.Reason, raised.Citations)
	}
	stands := slices.ContainsFunc(artifact.Risks, func(risk review.RiskFlag) bool { return risk.ID == "r1" })
	assert.True(t, stands, "it stands under its own id")
	letIn := slices.ContainsFunc(artifact.Risks, func(risk review.RiskFlag) bool {
		return risk.ID != "r1" && strings.Contains(strings.ToLower(risk.Reason), "contractor")
	})
	assert.True(t, letIn, "contractors are let in, which nobody settled")
	require.Len(t, artifact.ClosedRisks, 3)
	assert.Equal(t, review.RiskID("r2"), artifact.ClosedRisks[2].Risk.ID)
	assert.Equal(t, review.RiskNoLongerStands, artifact.ClosedRisks[2].Cause, "closed orders are kept")
}

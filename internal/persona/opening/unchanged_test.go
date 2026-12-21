package opening

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
)

// Shared openings stay reusable: a review handed no earlier findings gives
// every persona the bytes it gave before earlier findings could be shown.
func TestPrepare_WithNoEarlierFindingsTheOpeningIsAsBefore(t *testing.T) {
	r, p := inputs()

	assert.Equal(t, []inference.Segment{
		{Text: "<material kind=\"project_notes\">\nAGENTS.md, at the base revision\n\nRun task ci before committing.\n</material>\n\n<material kind=\"root_listing\">\nREADME.md\ngo.mod\npricing\n</material>\n\n<material kind=\"description\">\nOrders of ten or more items get 10 percent off.\n</material>\n\n<material kind=\"issue\">\n#42: Bulk discount\n\nTen or more.\n</material>\n\n<material kind=\"plan\">\nProduct: The README says pricing is shared by every checkout.\nIntent: Add an order total with a bulk discount.\nScope: whole, because it changes a helper every caller shares\n\nPartitions:\np1, examined by correctness, security\n  pricing/pricing.go @@ -8,0 +9,10 @@\n  tests is not examined here: no tests exist for this package\n\nExcluded:\n  pricing/mock_store.go @@ -0,0 +1,400 @@: generated\n</material>", Shared: true},
		{Text: "<material kind=\"diff\">\n@@ -8,0 +9,2 @@\n+func Total() {\n+}\n</material>\n\n<material kind=\"orientation\">\npricing/pricing.go, lines 1–2, at the change's head\n     1\tpackage pricing\n     2\t\n</material>\n\n<material kind=\"assessment\">\nConnections: Total calls Discount.\n\nQuestions:\n- Which quantities get the discount?\n</material>", Shared: true},
	}, prepare(t, r, p).Opening())
}

func TestPrepareSynthesis_WithNoEarlierFindingsTheOpeningIsAsBefore(t *testing.T) {
	prepared, err := PrepareSynthesis(synthesis())
	require.NoError(t, err)

	assert.Equal(t, []inference.Segment{{Text: "<material kind=\"description\">\nGive bulk orders a discount.\n</material>\n\n<material kind=\"plan\">\nIntent: Discount orders of ten or more.\nScope: whole\n\nPartitions:\np1, examined by correctness, security, intent_and_scope\n  app/orders.py @@ -4,1 +4,4 @@\n  tests is not examined here: no test changed\n\nExcluded:\n  gen/orders_pb2.py @@ -0,0 +0,0 @@: generated: protoc\n</material>\n\n<material kind=\"finding\">\np1-correctness-1 (correctness, advisory)\nAt: app/orders.py, lines 5–7\nProblem: A negative quantity is priced.\nImpact: Totals go negative.\nRemedy: Reject it.\nProposal: if quantity < 1: raise ValueError\nCites: app/orders.py, lines 5–7, at the change's head\n</material>\n\n<material kind=\"finding\">\np1-intent_and_scope-1 (intent_and_scope, blocking)\nAt: the change as a whole\nProblem: The service is not described.\nImpact: Reviewers miss it.\nRemedy: Describe it.\nQuotes the issue #7: \"Customers ask for it.\"\n</material>"}}, prepared.Opening())
}

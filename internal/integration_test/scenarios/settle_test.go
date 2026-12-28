package scenarios

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// One review of the change on a surface that keeps Panel's record and threads.
type settling struct {
	fixture *integration_test.Repository
	record  string
}

func (s *settling) review(t *testing.T, threads string, script integration_test.Script) (review.Artifact, map[string]any, *integration_test.Model) {
	t.Helper()
	record := result(`{}`)
	if s.record != "" {
		record = kept(s.record)
	}
	change := changeOn(s.fixture)
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize:   result(`{"version":"1.0-draft","capabilities":` + keepsThreads + `}`),
		surfacev1.MethodReadChange:   readChange(change),
		surfacev1.MethodReadRecord:   record,
		surfacev1.MethodReadPrevious: result(`{"threads":[` + threads + `]}`),
		surfacev1.MethodStillStands:  stands(change),
		surfacev1.MethodPublish:      result(`{"threads":[]}`),
	})
	m := integration_test.NewModel(t, script)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	code, _, stderr := reviewOnHost(t, hostSettings(t, ""), m.Provider, h, "--artifact", artifactPath)
	require.Equal(t, 0, code, stderr)
	published := h.sent("publish")[0]
	s.record = published["record"].(string)
	return writtenArtifact(t, artifactPath), published["review"].(map[string]any), m
}

func (s *settling) push(path, content string) {
	s.fixture.Write(path, content)
	s.fixture.Commit("Move on")
}

func TestSettle_ARiskAPersonResolvedRaisesNoFlagUntilItIsRaisedAgainOnChangedLines(t *testing.T) {
	fixture, _, _ := onTheHost(t)
	s := &settling{fixture: fixture}
	named := integration_test.Risk{Does: "Names the amount for every caller.", Kind: "allows", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2}}}
	first, _, _ := s.review(t, "", integration_test.Script{Risks: []integration_test.Risk{named}})
	require.Len(t, first.Risks, 1)
	id := string(first.Risks[0].ID)

	settled, published, m := s.review(t, `{"thread":"T1","risk":"`+id+`","resolved_by":"person","resolver":"jo"}`, integration_test.Script{})
	closed := []review.ClosedRisk{{Risk: first.Risks[0], Cause: review.RiskResolvedByPerson, By: "jo", At: first.Change.Standing.Head}}
	assert.Empty(t, settled.Risks)
	assert.Equal(t, closed, settled.ClosedRisks)
	assert.Equal(t, review.OutcomeApprovableClean, settled.Verdict.Outcome)
	assert.Empty(t, m.ScoutRequests())
	told := published["closed_risks"].([]any)[0].(map[string]any)
	assert.Equal(t, []any{id, "resolved_by_person", "jo"}, []any{told["id"], told["cause"], told["by"]})

	s.push("tests/test_orders.py", "def test_total():\n    assert total(2, 4) == 8\n")
	elsewhere, _, m := s.review(t, "", integration_test.Script{Risks: []integration_test.Risk{named}})
	assert.Empty(t, elsewhere.Risks, "it is not raised again while its lines are unchanged")
	assert.Equal(t, closed, elsewhere.ClosedRisks)
	assert.Contains(t, m.ScoutRequests()[0].Messages[0].Content[0].Text, "These risks from earlier reviews were settled; raise none of them again:\n- \""+id+"\"")

	s.push("app/orders.py", "def total(price, quantity):\n    amount = quantity * price\n    return amount\n")
	named.Earlier = first.Risks[0].ID
	again, _, m := s.review(t, "", integration_test.Script{Risks: []integration_test.Risk{named}})
	assert.Contains(t, m.ScoutRequests()[0].Messages[0].Content[0].Text, "only if what changed makes it a risk anew:\n- \""+id+"\"")
	require.Len(t, again.Risks, 1)
	assert.NotEqual(t, first.Risks[0].ID, again.Risks[0].ID, "a new risk, with a thread of its own")
	assert.Equal(t, first.Risks[0].ID, again.Risks[0].RecursOf)
	assert.Equal(t, review.OutcomeNeedsPerson, again.Verdict.Outcome)
}

func TestSettle_ARiskOnlyItsAuthorResolvedHasItsThreadReopenedSayingWhyItStillStands(t *testing.T) {
	fixture, _, _ := onTheHost(t)
	s := &settling{fixture: fixture}
	named := integration_test.Risk{Does: "Names the amount for every caller.", Kind: "allows", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2}}}
	first, _, _ := s.review(t, "", integration_test.Script{Risks: []integration_test.Risk{named}})
	require.Len(t, first.Risks, 1)
	id := string(first.Risks[0].ID)
	byAuthor := `{"thread":"T1","risk":"` + id + `","resolved_by":"author","resolver":"ann"}`
	reopened := func(published map[string]any) []any {
		risk := published["risks"].([]any)[0].(map[string]any)
		return []any{risk["id"], risk["reopen"], risk["reopen_reason"]}
	}

	s.push("tests/test_orders.py", "def test_total():\n    assert total(2, 4) == 8\n")
	unchanged, published, _ := s.review(t, byAuthor, integration_test.Script{})
	require.Len(t, unchanged.Risks, 1, "the author's word settles nothing")
	assert.Empty(t, unchanged.ClosedRisks)
	assert.Equal(t, review.OutcomeNeedsPerson, unchanged.Verdict.Outcome)
	since := string(first.Change.Standing.Head[:7])
	assert.Equal(t, []any{id, true, "its lines are unchanged since " + since + ", so this still stands"}, reopened(published))

	s.push("app/orders.py", "def total(price, quantity):\n    amount = quantity * price\n    return amount\n")
	named.Earlier = first.Risks[0].ID
	again, published, _ := s.review(t, byAuthor, integration_test.Script{Risks: []integration_test.Risk{named}})
	require.Len(t, again.Risks, 1)
	assert.Equal(t, []any{id, true, "raised again on the code as it now is"}, reopened(published))
	assert.Equal(t, again.Change.Standing.Head, again.Risks[0].RaisedAt)

	byProgram := `{"thread":"T1","risk":"` + id + `","resolved_by":"program"}`
	_, published, _ = s.review(t, byProgram, integration_test.Script{})
	assert.Equal(t, []any{id, nil, nil}, reopened(published), "a program's resolution is left alone")
}

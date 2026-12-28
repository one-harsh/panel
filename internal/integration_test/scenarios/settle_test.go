package scenarios

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/persona/opening"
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
	assert.Contains(t, m.ScoutRequests()[0].Messages[0].Content[0].Text, "report whatever those lines do beyond it, with its id in earlier:\n- \""+id+"\"")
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

func TestSettle_TheScoutWithdrawsARiskOnlyForAReplyItCanShowIsRight(t *testing.T) {
	fixture, _, _ := onTheHostWith(t, map[string]string{"docs/pricing.md": "Every caller may read the amount.\n"}, "")
	s := &settling{fixture: fixture}
	named := integration_test.Risk{Does: "Names the amount for every caller.", Kind: "allows", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2}}}
	first, _, _ := s.review(t, "", integration_test.Script{Risks: []integration_test.Risk{named}})
	require.Len(t, first.Risks, 1)
	id := string(first.Risks[0].ID)
	reply := func(role string) string {
		return `{"thread":"T1","risk":"` + id + `","replies":[{"by":"jo","role":"` + role + `","body":"docs/pricing.md allows it."}]}`
	}

	unread, _, m := s.review(t, reply("other"), integration_test.Script{})
	assert.Equal(t, first.Risks, unread.Risks)
	assert.Empty(t, m.Requests(opening.RepliesTask), "a stranger's reply is not put to the Scout")

	held, published, m := s.review(t, reply("author"), integration_test.Script{})
	assert.Equal(t, first.Risks, held.Risks, "it stands under the same id")
	assert.Equal(t, review.OutcomeNeedsPerson, held.Verdict.Outcome)
	assert.Contains(t, published["summary"], "Risks with a reply were put to the Scout: 1.")
	require.Len(t, m.Requests(opening.RepliesTask), 1)
	assert.Contains(t, m.Requests(opening.RepliesTask)[0].Opening[0].Text, "On "+id+", from jo, the change's author:\ndocs/pricing.md allows it.")
	require.Len(t, held.Usage, 1, "nothing else runs on a change that has not moved")

	const answer = `","result":"withdrawn","reason":"docs/pricing.md allows it.","citations":[{"path":"docs/pricing.md","start_line":1,"end_line":1`
	withdrawn, published, _ := s.review(t, reply("author"), integration_test.Script{Replies: func(turn integration_test.Turn) inference.Response {
		switch turn.Number {
		case 1:
			return integration_test.Call("read_file", `{"path":"docs/pricing.md","at":"base"}`)
		case 2:
			return integration_test.Call("answer_risk", `{"id":"`+id+answer+`}]}`)
		}
		return integration_test.Call("answer_risk", `{"id":"`+id+answer+`,"at":"base"}]}`)
	}})
	closed := []review.ClosedRisk{{Risk: first.Risks[0], Cause: review.RiskWithdrawn, Reason: "docs/pricing.md allows it.",
		Citations: []review.CodeRef{{Path: "docs/pricing.md", StartLine: 1, EndLine: 1, At: review.SideBase}}, At: first.Change.Standing.Head}}
	assert.Empty(t, withdrawn.Risks)
	assert.Equal(t, closed, withdrawn.ClosedRisks)
	assert.Equal(t, review.OutcomeApprovableClean, withdrawn.Verdict.Outcome)
	told := published["closed_risks"].([]any)[0].(map[string]any)
	assert.Equal(t, []any{id, "withdrawn", "docs/pricing.md allows it."}, []any{told["id"], told["cause"], told["reason"]})

	s.push("tests/test_orders.py", "def test_total():\n    assert total(2, 4) == 8\n")
	later, _, m := s.review(t, reply("author"), integration_test.Script{})
	assert.Empty(t, later.Risks)
	assert.Equal(t, closed, later.ClosedRisks)
	assert.Empty(t, m.Requests(opening.RepliesTask), "a settled risk is not answered again")
}

// Nothing is silently lost: a risk stands while its replies are unanswered.
func TestSettle_ARiskStandsWhenItsRepliesAreNotAnswered(t *testing.T) {
	fixture, _, _ := onTheHost(t)
	s := &settling{fixture: fixture}
	first, _, _ := s.review(t, "", integration_test.Script{Risks: []integration_test.Risk{
		{Does: "Names the amount for every caller.", Kind: "allows", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2}}}}})
	require.Len(t, first.Risks, 1)

	second, _, _ := s.review(t, `{"thread":"T1","risk":"`+string(first.Risks[0].ID)+`","replies":[{"by":"jo","role":"writer","body":"It is fine."}]}`,
		integration_test.Script{Replies: func(integration_test.Turn) inference.Response {
			return inference.Response{Content: []inference.Block{{Kind: inference.BlockText, Text: "It is fine."}}, Stop: inference.StopFinished}
		}})

	assert.Equal(t, first.Risks, second.Risks)
	require.Len(t, second.Coverage.Shortfalls, 1)
	assert.Contains(t, second.Coverage.Shortfalls[0].Reason, "replies on risks were not answered, so the risks stay open: ")
	assert.Equal(t, []review.Outcome{review.OutcomeNeedsPerson, review.OutcomeIncomplete}, second.Verdict.Holds)
}

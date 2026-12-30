package scenarios

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func companionSession(t *testing.T, events ...string) *persona.MockConn {
	t.Helper()
	conn := persona.NewMockConn(t)
	for _, event := range events {
		conn.EXPECT().RoundTrip(mock.Anything, mock.Anything).Return(json.RawMessage(event), nil).Once()
	}
	return conn
}

func TestCompanion_OneSpecialistsReturnLetsAnotherFinish(t *testing.T) {
	fixture, standing := ordersChange(t)
	// Include the generated file so its exclusion doesn't independently
	// require a person to review the change.
	scoutPlan := strings.Replace(plan, `"decision":"exclude","source":"proto/x.proto"`, `"decision":"review"`, 1)
	const (
		spent  = `{"Usage":{"InputTokens":149900,"OutputTokens":100}}`
		finish = `{"Call":{"ID":"f","Name":"finish","Input":{}}}`
	)
	// Correctness spends its full share before asking to read. Only security
	// returns tokens, so the file contents can reach correctness only if
	// the Convener grants it some of that return.
	correctness := companionSession(t, spent, `{"Call":{"ID":"r","Name":"read_file","Input":{"path":"app/orders.py"}}}`)
	correctness.EXPECT().RoundTrip(mock.Anything, mock.MatchedBy(func(call *jsonrpc.Call) bool {
		var reply struct{ Content string }
		return json.Unmarshal(call.Params, &reply) == nil && strings.Contains(reply.Content, "return amount")
	})).Return(json.RawMessage(finish), nil).Once()
	correctness.EXPECT().RoundTrip(mock.Anything, mock.Anything).Return(json.RawMessage(`{"Usage":{"InputTokens":150000,"OutputTokens":200}}`), nil).Once()
	// Substitute a connection for each process. The real exchange handles
	// the Convener's assignment, including its pool seat and tools.
	connections := map[review.Lens]*persona.MockConn{
		"":                        companionSession(t, `{"Call":{"ID":"p","Name":"submit_plan","Input":`+scoutPlan+`}}`, `{"Usage":{"OutputTokens":100}}`),
		review.LensCorrectness:    correctness,
		review.LensSecurity:       companionSession(t, finish, `{"Usage":{"OutputTokens":100}}`),
		review.LensIntentAndScope: companionSession(t, finish, spent),
	}
	companion := persona.Companion{Logger: logging.Nop()}
	runner := convener.NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, a persona.Assignment, box persona.Toolbox) (persona.Result, error) {
			return companion.Exchange(ctx, connections[a.Lens], a, box)
		},
	).Times(len(connections))
	artifact := reviewWithRunner(t, runner, fixture, standing)
	require.Empty(t, artifact.Coverage.Shortfalls)
	require.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)

	adapter := herald.NewMockAdapter(t)
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error) {
		return surfacev1.StillStandsResult{Stands: true, Now: &params.Change}, nil
	}).Once()
	adapter.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(p surfacev1.PublishParams) bool {
		return len(p.Review.Shortfalls) == 0 && p.Review.Verdict.Outcome == surfacev1.Outcome(artifact.Verdict.Outcome)
	})).Return(surfacev1.PublishResult{}, nil).Once()
	relay := herald.NewRelay(adapter, surfacev1.Capabilities{}, "", herald.Retry{Attempts: 1}, logging.Nop())
	require.NoError(t, relay.Publish(t.Context(), artifact))
}

func TestCompanion_LosingTheCompanionKeepsItsFinding(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	change := review.Change{
		Standing:    review.Standing{Head: "head", MergeBase: "base", Target: "main"},
		Description: "Discount orders of ten or more.",
	}
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(ctx, change.Standing.Head, "orders.py").Return([]byte("if quantity > 10:\n    discount()\n"), nil)
	specialist := kit.NewSpecialist(reader, change, change.Standing.MergeBase, review.LensCorrectness, "p1", "9c0d1e2f3a4b", nil, false, logging.Nop())
	panel, peer := net.Pipe()
	defer peer.Close()
	stream := jsonrpc.NewStream(panel, panel)
	defer stream.Close(ctx)
	// The last reply is a declaration. The companion's output ends before finish.
	go func() {
		defer peer.Close()
		requests := bufio.NewReader(peer)
		for _, frame := range []string{
			`{"jsonrpc":"2.0","id":1,"result":{"Usage":{"InputTokens":100,"OutputTokens":10}}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"Call":{"ID":"a","Name":"read_file","Input":{"path":"orders.py"}}}}`,
			`{"jsonrpc":"2.0","id":3,"result":{"Call":{"ID":"b","Name":"record_finding","Input":{"severity":"blocking","anchor":{"kind":"lines","path":"orders.py","start_line":1,"end_line":1},"problem":"Ten items receive no discount.","impact":"Customers pay full price.","remedy":"Use quantity >= 10.","citations":[{"path":"orders.py","start_line":1,"end_line":1}]}}}}`,
		} {
			if _, err := requests.ReadBytes('\n'); err != nil {
				return
			}
			if _, err := fmt.Fprintln(peer, frame); err != nil {
				return
			}
		}
	}()
	runner := persona.Companion{Logger: logging.Nop()}
	result, err := runner.Exchange(ctx, stream, persona.Assignment{
		Persona: "specialist", Lens: review.LensCorrectness, Partition: "p1",
		Model: "model", Charter: charter.Specialists(), Task: "Examine the discount.",
		OutputCeiling: 128000, Budget: persona.Budget{Tokens: 150000},
	}, specialist.Box)
	require.NoError(t, err)
	require.False(t, result.Finished)
	require.NotEmpty(t, result.Shortfall)
	require.Equal(t, 10, result.Usage.OutputTokens)
	findings := specialist.Declarations.Declared(ctx).Findings
	require.Len(t, findings, 1)
	require.Equal(t, review.SeverityBlocking, findings[0].Severity)
}

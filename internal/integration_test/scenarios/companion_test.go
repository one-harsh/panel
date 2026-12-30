package scenarios

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/protocol/jsonrpc"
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
	fixture := featureBranch(t)
	dir := t.TempDir()
	settingsPath, artifactPath := filepath.Join(dir, "panel.yaml"), filepath.Join(dir, "review.json")
	transcripts := filepath.Join(dir, "transcripts")
	require.NoError(t, os.WriteFile(settingsPath, []byte("providers: {main: {companion: codex}}\n"+
		"model: {name: some-model, provider: main}\nbudget: {token_cap: 1000000}\n"+
		"transcripts: {directory: "+transcripts+"}\n"), 0o600))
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
	launcher, terminal := publishedTo(t)
	t.Chdir(fixture.Dir)
	var stdout, stderr bytes.Buffer
	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath}, &stdout, &stderr,
		func(_ settings.Settings, _ io.Writer, _ *logging.Logger) (cli.Wiring, error) {
			return cli.Wiring{
				Runner: func(recorded persona.Transcript) convener.Runner {
					companion.Transcript = recorded
					return runner
				},
				Terminal: launcher,
			}, nil
		})
	require.Equal(t, 0, code, stderr.String())
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal([]byte(read(t, dir, "review.json")), &artifact))
	require.Empty(t, artifact.Coverage.Shortfalls)
	require.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)
	publication := terminal.publication()
	require.Empty(t, publication.Shortfalls)
	require.Equal(t, string(artifact.Verdict.Outcome), string(publication.Verdict.Outcome))

	files, err := os.ReadDir(transcripts)
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Contains(t, stdout.String(), filepath.Join(transcripts, files[0].Name()))
	contents := read(t, transcripts, files[0].Name())
	require.Contains(t, contents, "return amount")
	require.Contains(t, contents, `"tool":"read_file"`)
	require.Contains(t, contents, `"finished":true`)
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

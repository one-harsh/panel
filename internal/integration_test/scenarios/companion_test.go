package scenarios

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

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

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

const (
	head              = "9f2c0000000000000000000000000000000000aa"
	initializeRequest = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"versions":["1.0"],"repository":"acme/shop","change":"42"}}`
)

func yes() *bool { v := true; return &v }

var change = surfacev1.Change{Repository: "acme/shop", Head: head, Target: "main", MergeBase: head}

func served(t *testing.T, adapter Adapter, requests ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	var scoped []string
	require.NoError(t, Serve(context.Background(), strings.NewReader(strings.Join(requests, "\n")+"\n"), &out, adapter, func(ctx context.Context, call *jsonrpc.Call) (context.Context, func(error)) {
		scoped = append(scoped, call.Method)
		return ctx, func(error) {}
	}))
	var answers []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var answer map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &answer))
		answers = append(answers, answer)
	}
	assert.Len(t, scoped, len(requests), "every call is scoped")
	return answers
}

func TestServe_AnAdapterIsHeldToTheContractAndToWhatItDeclared(t *testing.T) {
	adapter := NewMockAdapter(t)
	adapter.EXPECT().Initialize(mock.Anything, mock.Anything).
		Return(surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{Reads: &surfacev1.CapabilitiesReads{Issues: yes()}}}, nil)
	adapter.EXPECT().ReadChange(mock.Anything).Return(surfacev1.ReadChangeResult{Change: change, Description: "d",
		Discussion: []surfacev1.Comment{{ID: "c1", Author: "a", Role: surfacev1.CommentRoleAuthor, Body: "b", At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}}, nil)
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(surfacev1.StillStandsResult{}, &surfacev1.CouldNotRead{Message: "down", Retryable: true})
	stillStands := `{"jsonrpc":"2.0","id":4,"method":"still_stands","params":{"change":{"repository":"acme/shop","head":"` + head + `","target":"main","merge_base":"` + head + `"}}}`

	answers := served(t, adapter,
		`{"jsonrpc":"2.0","id":0,"method":"read_change","params":{}}`,
		initializeRequest,
		`{"jsonrpc":"2.0","id":2,"method":"read_change","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"versions":[]}}`,
		stillStands,
		`{"jsonrpc":"2.0","id":5,"method":"publish","params":{"key":"k"}}`,
	)

	require.Len(t, answers, 6)
	assert.Equal(t, -32600.0, answers[0]["error"].(map[string]any)["code"], "nothing before initialize")
	read := answers[2]["result"].(map[string]any)
	assert.Equal(t, []any{}, read["issues"], "a declared read with nothing in it is sent empty")
	assert.NotContains(t, read, "discussion", "a read not declared is never sent")
	assert.Equal(t, -32602.0, answers[3]["error"].(map[string]any)["code"], "parameters checked against the contract")
	assert.Equal(t, map[string]any{"code": -32000.0, "message": "down", "data": map[string]any{"retryable": true}}, answers[4]["error"])
	assert.Equal(t, -32602.0, answers[5]["error"].(map[string]any)["code"], "publish's parameters checked before the adapter is reached")
}

func TestServe_APanickingAdapterAnswersAnInternalError(t *testing.T) {
	adapter := NewMockAdapter(t)
	adapter.EXPECT().Initialize(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, surfacev1.InitializeParams) (surfacev1.InitializeResult, error) {
		panic("adapter bug")
	})

	answers := served(t, adapter, initializeRequest)

	assert.Equal(t, map[string]any{"code": -32603.0, "message": "internal error"}, answers[0]["error"])
}

func TestSession_BothSidesOverOnePairOfStreams(t *testing.T) {
	adapter := NewMockAdapter(t)
	adapter.EXPECT().Initialize(mock.Anything, mock.Anything).Return(surfacev1.InitializeResult{Version: surfacev1.Version1,
		Capabilities: surfacev1.Capabilities{Actions: &surfacev1.CapabilitiesActions{Check: yes()}}}, nil)
	var asked surfacev1.PublishParams
	adapter.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error) {
		asked = params
		return surfacev1.PublishResult{Threads: []surfacev1.Placement{}}, nil
	})
	toAdapter, fromPanel := io.Pipe()
	toPanel, fromAdapter := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Serve(context.Background(), toAdapter, fromAdapter, adapter, unscoped)
		_ = fromAdapter.Close()
	}()
	calling, err := client.New(jsonrpc.NewStream(toPanel, fromPanel), unscoped, client.Options{Timeout: time.Second})
	require.NoError(t, err)

	_, err = calling.Initialize(context.Background(), surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"})
	require.NoError(t, err)
	_, err = calling.Publish(context.Background(), surfacev1.PublishParams{Key: "k1", Change: change,
		Review: surfacev1.Publication{
			Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked}},
			Risks:   []surfacev1.Risk{}, Shortfalls: []surfacev1.Shortfall{}, Findings: []surfacev1.Finding{}, Excluded: []surfacev1.Exclusion{},
			RulesNotApplied: []surfacev1.RuleNotApplied{}, Usage: []surfacev1.PersonaUsage{},
		},
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesSet, Approve: true, Check: surfacev1.ActionsCheckFailure},
	})
	require.NoError(t, fromPanel.Close())

	require.NoError(t, err)
	assert.Equal(t, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckFailure}, asked.Actions,
		"undeclared actions arrive as leave and false")
	assert.NoError(t, <-done, "the adapter stops serving once its input ends")
}

func unscoped(ctx context.Context, _ *jsonrpc.Call) (context.Context, func(error)) {
	return ctx, func(error) {}
}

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
	initializeRequest = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"versions":["1.0-draft"],"repository":"acme/shop","change":"42"}}`
)

func yes() *bool { v := true; return &v }

var change = surfacev1.Change{Repository: "acme/shop", Head: head, Target: "main", MergeBase: head}

func served(t *testing.T, adapter Adapter, requests ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, Serve(context.Background(), strings.NewReader(strings.Join(requests, "\n")+"\n"), &out, adapter))
	var answers []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var answer map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &answer))
		answers = append(answers, answer)
	}
	return answers
}

func TestServe_AnAdapterIsHeldToTheContractAndToWhatItDeclared(t *testing.T) {
	adapter := NewMockAdapter(t)
	adapter.EXPECT().Initialize(mock.Anything, mock.Anything).
		Return(surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{Reads: &surfacev1.CapabilitiesReads{Issues: yes()}}}, nil)
	adapter.EXPECT().ReadChange(mock.Anything).Return(surfacev1.ReadChangeResult{Change: change, Description: "d",
		Discussion: []surfacev1.Comment{{ID: "c1", Author: "a", Role: surfacev1.RoleAuthor, Body: "b", At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}}, nil)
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

func TestServe_ARefusedHandshakeUnlocksNothing(t *testing.T) {
	adapter := NewMockAdapter(t)
	adapter.EXPECT().Initialize(mock.Anything, mock.Anything).
		Return(surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{Threads: &surfacev1.CapabilitiesThreads{Replies: yes()}}}, nil)

	answers := served(t, adapter, initializeRequest, `{"jsonrpc":"2.0","id":2,"method":"read_change","params":{}}`)

	require.Len(t, answers, 2)
	assert.Equal(t, -32603.0, answers[0]["error"].(map[string]any)["code"], "a declaration that breaks the contract is the adapter failing")
	assert.Equal(t, -32600.0, answers[1]["error"].(map[string]any)["code"], "nothing but initialize until a declaration has passed the contract")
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
		done <- Serve(context.Background(), toAdapter, fromAdapter, adapter)
		_ = fromAdapter.Close()
	}()
	calling, err := client.New(jsonrpc.NewStream(toPanel, fromPanel), client.Options{Timeout: time.Second})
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
	require.NoError(t, calling.Close(context.Background()))

	require.NoError(t, err)
	assert.Equal(t, surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckFailure}, asked.Actions,
		"undeclared actions arrive as leave and false")
	assert.NoError(t, <-done, "the adapter stops serving once its input ends")
}

func TestServe_OnlyAnAdapterThatReadsItsRecordBackIsAskedForIt(t *testing.T) {
	const readRecord = `{"jsonrpc":"2.0","id":2,"method":"read_record","params":{}}`
	declaring := func(t *testing.T) *MockAdapter {
		adapter := NewMockAdapter(t)
		adapter.EXPECT().Initialize(mock.Anything, mock.Anything).
			Return(surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{Record: yes()}}, nil).Once()
		return adapter
	}
	record := "1.H4sI"
	keeper := NewMockRecordKeeper(t)
	keeper.EXPECT().ReadRecord(mock.Anything).Return(surfacev1.ReadRecordResult{Record: &record}, nil).Once()

	answers := served(t, struct {
		Adapter
		RecordKeeper
	}{declaring(t), keeper}, initializeRequest, readRecord)
	assert.Equal(t, map[string]any{"record": record}, answers[1]["result"])

	answers = served(t, declaring(t), initializeRequest, readRecord)
	assert.Equal(t, -32601.0, answers[1]["error"].(map[string]any)["code"])
}

func TestServe_OnlyAnAdapterThatMarksRequestsIsAskedTo(t *testing.T) {
	const acknowledge = `{"jsonrpc":"2.0","id":2,"method":"acknowledge","params":{"request":"4051"}}`
	declaring := func(t *testing.T) *MockAdapter {
		adapter := NewMockAdapter(t)
		adapter.EXPECT().Initialize(mock.Anything, mock.Anything).
			Return(surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{Acknowledge: yes()}}, nil).Once()
		return adapter
	}
	acknowledger := NewMockAcknowledger(t)
	acknowledger.EXPECT().Acknowledge(mock.Anything, surfacev1.AcknowledgeParams{Request: "4051"}).Return(nil).Once()

	answers := served(t, struct {
		Adapter
		Acknowledger
	}{declaring(t), acknowledger}, initializeRequest, acknowledge)
	assert.Equal(t, map[string]any{}, answers[1]["result"])

	answers = served(t, declaring(t), initializeRequest, acknowledge)
	assert.Equal(t, -32601.0, answers[1]["error"].(map[string]any)["code"])
}

func TestServe_OnlyAnAdapterThatKeepsThreadsIsAskedForThem(t *testing.T) {
	const readPrevious = `{"jsonrpc":"2.0","id":2,"method":"read_previous","params":{}}`
	declaring := func(t *testing.T) *MockAdapter {
		adapter := NewMockAdapter(t)
		adapter.EXPECT().Initialize(mock.Anything, mock.Anything).Return(surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{
			PreviousReview: yes(), Record: yes(), Threads: &surfacev1.CapabilitiesThreads{Lines: yes(), Replies: yes()}}}, nil).Once()
		return adapter
	}
	keeper, finding := NewMockThreadKeeper(t), "f1"
	keeper.EXPECT().ReadPrevious(mock.Anything).Return(surfacev1.ReadPreviousResult{Threads: []surfacev1.Thread{{Thread: "T1", Finding: &finding}}}, nil).Once()

	answers := served(t, struct {
		Adapter
		ThreadKeeper
	}{declaring(t), keeper}, initializeRequest, readPrevious)
	assert.Equal(t, map[string]any{"threads": []any{map[string]any{"thread": "T1", "finding": "f1"}}}, answers[1]["result"])

	answers = served(t, declaring(t), initializeRequest, readPrevious)
	assert.Equal(t, -32601.0, answers[1]["error"].(map[string]any)["code"])
}

func TestServe_OnlyAnAdapterThatConversesIsAskedQuestions(t *testing.T) {
	const (
		read   = `{"jsonrpc":"2.0","id":2,"method":"read_message","params":{"message":"3312"}}`
		answer = `{"jsonrpc":"2.0","id":3,"method":"answer","params":{"message":"3312","change":{"repository":"acme/shop","head":"` + head + `","target":"main","merge_base":"` + head + `"},"answer":{"failed":"out of time"}}}`
	)
	declaring := func(t *testing.T) *MockAdapter {
		adapter := NewMockAdapter(t)
		adapter.EXPECT().Initialize(mock.Anything, mock.Anything).
			Return(surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{Conversation: yes()}}, nil).Once()
		return adapter
	}
	converser, why := NewMockConverser(t), "out of time"
	converser.EXPECT().ReadMessage(mock.Anything, surfacev1.ReadMessageParams{Message: "3312"}).
		Return(surfacev1.ReadMessageResult{Message: surfacev1.Comment{ID: "IC_1", Role: surfacev1.RoleWriter}, CanWrite: true}, nil).Once()
	converser.EXPECT().Answer(mock.Anything, surfacev1.AnswerParams{Message: "3312",
		Change: surfacev1.Change{Repository: "acme/shop", Head: head, Target: "main", MergeBase: head}, Answer: surfacev1.MessageAnswer{Failed: &why}}).Return(nil).Once()

	answers := served(t, struct {
		Adapter
		Converser
	}{declaring(t), converser}, initializeRequest, read, answer)
	assert.Equal(t, true, answers[1]["result"].(map[string]any)["can_write"])
	assert.Equal(t, map[string]any{}, answers[2]["result"])

	answers = served(t, declaring(t), initializeRequest, read, answer)
	for _, refused := range answers[1:] {
		assert.Equal(t, -32601.0, refused["error"].(map[string]any)["code"])
	}
}

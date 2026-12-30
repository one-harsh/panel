package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

const (
	initialized = `{"id":1,"result":{}}`
	threadOpen  = `{"id":2,"result":{"thread":{"id":"t1"},"model":"some-model","isolatedDynamicTools":true}}`
	turnOpen    = `{"id":3,"result":{}}`
	aRead       = `{"id":"q1","method":"item/tool/call","params":{"callId":"c1","tool":"read_file","arguments":{"path":"a.go"}}}`
	turnDone    = `{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`
)

// The App Server's side of the exchange, written out in advance, and what it
// was sent.
func codexSaying(lines ...string) (*server, *bytes.Buffer) {
	sent := &bytes.Buffer{}
	return &server{open: func() (io.Writer, io.Reader, error) {
		return sent, strings.NewReader(strings.Join(lines, "\n")), nil
	}}, sent
}

func start(t *testing.T, s *server) (companion.Event, error) {
	t.Helper()
	assignment, err := json.Marshal(companion.Assignment{
		Model: "some-model", Effort: "medium", Charter: "the charter",
		Opening: []inference.Segment{{Text: "shared ", Shared: true}, {Text: "partition"}}, Task: "the task",
		Tools: []inference.Tool{{Name: "read_file", Description: "Read a file.", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	})
	require.NoError(t, err)
	return ask(t, s, "start", assignment)
}

func ask(t *testing.T, s *server, method string, params json.RawMessage) (companion.Event, error) {
	t.Helper()
	answer, err := s.handle(t.Context(), &jsonrpc.Call{ID: json.RawMessage("1"), Method: method, Params: params})
	if err != nil {
		return companion.Event{}, err
	}
	var event companion.Event
	require.NoError(t, json.Unmarshal(answer, &event))
	return event, nil
}

func TestServer_StartsAThreadWithThePersonasInputsAndNoOthers(t *testing.T) {
	s, sent := codexSaying(initialized, `{"method":"thread/started","params":{}}`, threadOpen, turnOpen, aRead)

	event, err := start(t, s)

	require.NoError(t, err)
	assert.Equal(t, &inference.ToolCall{ID: "c1", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)}, event.Call)
	lines := strings.Split(strings.TrimSpace(sent.String()), "\n")
	require.Len(t, lines, 4)
	var thread struct {
		Params struct {
			BaseInstructions     string
			IsolatedDynamicTools bool
			Environments         []string
			DynamicTools         json.RawMessage
			ApprovalPolicy       string
			Ephemeral            bool
		}
	}
	require.NoError(t, json.Unmarshal([]byte(lines[2]), &thread))
	assert.Equal(t, "the charter", thread.Params.BaseInstructions)
	assert.True(t, thread.Params.IsolatedDynamicTools)
	assert.Equal(t, []string{}, thread.Params.Environments)
	assert.JSONEq(t, `[{"type":"function","name":"read_file","description":"Read a file.","inputSchema":{"type":"object"}}]`, string(thread.Params.DynamicTools))
	assert.Equal(t, "never", thread.Params.ApprovalPolicy)
	assert.True(t, thread.Params.Ephemeral)
	assert.Contains(t, lines[3], `"text":"shared partition\nthe task"`)
	assert.Contains(t, lines[3], `"effort":"medium"`)
}

func TestServer_OnlySpecialistsGetTheSeverityAddendum(t *testing.T) {
	for _, persona := range []string{"scout", "specialist", "synthesizer"} {
		t.Run(persona, func(t *testing.T) {
			s, sent := codexSaying(initialized, threadOpen, turnOpen, turnDone)
			params, err := json.Marshal(companion.Assignment{Persona: persona, Model: "some-model", Charter: "the charter"})
			require.NoError(t, err)
			_, err = ask(t, s, "start", params)
			require.NoError(t, err)

			var thread struct {
				Params struct {
					BaseInstructions      string
					DeveloperInstructions string
				}
			}
			require.NoError(t, json.Unmarshal(bytes.Split(sent.Bytes(), []byte("\n"))[2], &thread))
			assert.Equal(t, "the charter", thread.Params.BaseInstructions)
			assert.Contains(t, thread.Params.DeveloperInstructions, "Use only the tools provided for this assignment.")
			assert.Equal(t, persona == "specialist", strings.Contains(thread.Params.DeveloperInstructions, "Weigh both the likelihood and the consequence."))
		})
	}
}

func TestServer_OnlyTranscriptsRequestSummariesAndForwardCompletedMessages(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		s, sent := codexSaying(initialized, threadOpen, turnOpen,
			`{"method":"item/completed","params":{"item":{"type":"userMessage","text":"the opening"}}}`,
			`{"method":"item/completed","params":{"item":{"type":"reasoning","summary":["first","second"]}}}`,
			`{"method":"item/agentMessage/delta","params":{"delta":"part"}}`,
			`{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"the message"}}}`,
			aRead)
		a := companion.Assignment{Persona: "specialist", Model: "some-model", Transcript: enabled}
		params, err := json.Marshal(a)
		require.NoError(t, err)
		event, err := ask(t, s, "start", params)
		require.NoError(t, err)
		assert.Equal(t, enabled, strings.Contains(sent.String(), `"summary":"auto"`))
		if enabled {
			assert.Equal(t, developerInstructions(a), event.Instructions)
			event, err = ask(t, s, "next", nil)
			require.NoError(t, err)
			assert.Equal(t, "first\n\nsecond", event.Summary)
			event, err = ask(t, s, "next", nil)
			require.NoError(t, err)
			assert.Equal(t, "the message", event.Text)
			event, err = ask(t, s, "next", nil)
			require.NoError(t, err)
		}
		require.NotNil(t, event.Call)
		assert.Equal(t, "c1", event.Call.ID)
	}
}

func TestServer_AToolsResultAnswersTheCallCodexMade(t *testing.T) {
	s, sent := codexSaying(initialized, threadOpen, turnOpen, aRead,
		`{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":900,"cachedInputTokens":600,"outputTokens":50}}}}`, turnDone)
	_, err := start(t, s)
	require.NoError(t, err)
	sent.Reset()

	used, err := ask(t, s, "next", json.RawMessage(`{"CallID":"c1","Content":"not run","IsError":true}`))
	require.NoError(t, err)
	ended, err := ask(t, s, "next", json.RawMessage(`null`))
	require.NoError(t, err)

	assert.JSONEq(t, `{"id":"q1","result":{"success":false,"contentItems":[{"type":"inputText","text":"not run"}]}}`, sent.String())
	assert.Equal(t, &inference.Usage{InputTokens: 300, CachedTokens: 600, OutputTokens: 50}, used.Usage)
	assert.True(t, ended.End)
}

func TestServer_AResultForAnotherCallIsRefused(t *testing.T) {
	s, sent := codexSaying(initialized, threadOpen, turnOpen, aRead)
	_, err := start(t, s)
	require.NoError(t, err)
	sent.Reset()

	_, err = ask(t, s, "next", json.RawMessage(`{"CallID":"c2","Content":"x"}`))

	assert.ErrorContains(t, err, "the pending tool result")
	assert.Empty(t, sent.String())
}

func TestServer_AFailureIsAnsweredWithItsReason(t *testing.T) {
	for name, tc := range map[string]struct {
		lines []string
		says  string
	}{
		"Codex refuses": {[]string{initialized, `{"id":2,"error":{"code":-32600,"message":"no such model"}}`}, "Codex: no such model"},
		"another model": {[]string{initialized, strings.Replace(threadOpen, "some-model", "other", 1)}, `the App Server started "other", not "some-model"`},
		"a Codex that does not isolate the thread": {[]string{initialized, strings.Replace(threadOpen, `,"isolatedDynamicTools":true`, "", 1)}, "update it"},
		"a failed turn": {[]string{initialized, threadOpen, turnOpen,
			`{"method":"turn/completed","params":{"turn":{"status":"failed","error":{"message":"401 Unauthorized"}}}}`}, "Codex: 401 Unauthorized"},
		"an interrupted turn":           {[]string{initialized, threadOpen, turnOpen, strings.Replace(turnDone, "completed\"}}", "interrupted\"}}", 1)}, `"interrupted"`},
		"Codex asks for something else": {[]string{initialized, threadOpen, turnOpen, `{"id":"q","method":"item/commandExecution/requestApproval","params":{}}`}, "unexpected App Server request"},
		"Codex stops":                   {[]string{initialized}, "the App Server stopped"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := codexSaying(tc.lines...)

			_, err := start(t, s)

			var answered *jsonrpc.Error
			require.ErrorAs(t, err, &answered, "jsonrpc.Serve hides any other error")
			assert.Contains(t, answered.Message, tc.says)
		})
	}
}

func TestServer_ACodexThatCannotBeStartedSaysSo(t *testing.T) {
	s := &server{open: func() (io.Writer, io.Reader, error) {
		return nil, nil, errors.New("executable file not found in $PATH")
	}}

	_, err := start(t, s)

	assert.ErrorContains(t, err, "starting Codex: executable file not found")
}

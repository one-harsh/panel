package responses

import (
	"encoding/json"
	"testing"

	sdk "github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/instruction"
)

const reasoningItem = `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"weighing it"},{"type":"summary_text","text":"and more"}],"encrypted_content":"opaque-1"}`

// One field of the request as it goes on the wire.
func field(t *testing.T, params sdk.ResponseNewParams, name string) string {
	t.Helper()
	encoded, err := json.Marshal(params)
	require.NoError(t, err)
	var decoded map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	return string(decoded[name])
}

func toWire(t *testing.T, request inference.Request) sdk.ResponseNewParams {
	t.Helper()
	params, err := toParams(request)
	require.NoError(t, err)
	return params
}

var instructions = instruction.Of("You are a Specialist.")

const charter = `{"role":"developer","content":[{"text":"You are a Specialist.","type":"input_text"}]}`

func text(role inference.Role, text string) inference.Message {
	return inference.Message{Role: role, Content: []inference.Block{{Kind: inference.BlockText, Text: text}}}
}

// Reviewed material goes in the opening, so it reaches the model as part of a
// user message and never where the model takes its instructions.
func TestToParams_SendsTheCharterFirstAndTheOpeningAtTheStartOfTheFirstUserMessage(t *testing.T) {
	request := inference.Request{
		Model:        "some-model",
		Instructions: instructions,
		Opening: []inference.Segment{
			{Text: "what every persona in the review reads", Shared: true},
			{Text: "what a partition's personas read", Shared: true},
			{Text: "one persona's assignment"},
		},
		Messages: []inference.Message{text(inference.RoleUser, "begin")},
	}

	sent := toWire(t, request)

	assert.JSONEq(t, `[`+charter+`, {"role": "user", "content": [
		{"type": "input_text", "text": "what every persona in the review reads"},
		{"type": "input_text", "text": "what a partition's personas read"},
		{"type": "input_text", "text": "one persona's assignment"},
		{"type": "input_text", "text": "begin"}
	]}]`, field(t, sent, "input"))
	assert.JSONEq(t, `"some-model"`, field(t, sent, "model"))
	assert.Empty(t, field(t, sent, "instructions"))
}

func TestToParams_AnOpeningWithNothingAfterItIsTheFirstUserMessageOnItsOwn(t *testing.T) {
	request := inference.Request{Instructions: instructions, Model: "m", Opening: []inference.Segment{{Text: "shared material", Shared: true}}}

	sent := toWire(t, request)

	assert.JSONEq(t, `[`+charter+`, {"role": "user", "content": [
		{"type": "input_text", "text": "shared material"}
	]}]`, field(t, sent, "input"))
}

// Panel sends each persona's reasoning back itself, so the endpoint keeps
// nothing of a review.
func TestToParams_AsksTheEndpointToKeepNothingAndToReturnReasoningWhole(t *testing.T) {
	sent := toWire(t, inference.Request{Instructions: instructions, Model: "m"})

	assert.Equal(t, "false", field(t, sent, "store"))
	assert.JSONEq(t, `["reasoning.encrypted_content"]`, field(t, sent, "include"))
	assert.Empty(t, field(t, sent, "service_tier"))
	assert.Empty(t, field(t, sent, "safety_identifier"))
}

func TestToParams_ARequestWithoutInstructionsIsRefused(t *testing.T) {
	for name, given := range map[string]instruction.Text{
		"none":  {},
		"blank": instruction.Of(" \n"),
	} {
		t.Run(name, func(t *testing.T) {
			request := inference.Request{Model: "m", Instructions: given, Opening: []inference.Segment{{Text: "shared material", Shared: true}}}

			_, err := toParams(request)

			assert.ErrorContains(t, err, "instructions")
		})
	}
}

func TestToParams_ARequestItCannotBuildIsRefused(t *testing.T) {
	cases := map[string]struct {
		request inference.Request
		want    string
	}{
		"an opening ahead of an assistant message": {
			inference.Request{Opening: []inference.Segment{{Text: "material"}}, Messages: []inference.Message{text(inference.RoleAssistant, "hello")}},
			"first user message",
		},
		"a tool schema that is no object": {inference.Request{Tools: []inference.Tool{{Name: "read_file", InputSchema: json.RawMessage(`[]`)}}}, "read_file"},
		"a tool schema that is null":      {inference.Request{Tools: []inference.Tool{{Name: "read_file", InputSchema: json.RawMessage(`null`)}}}, "read_file"},
		"an unknown role":                 {inference.Request{Messages: []inference.Message{{Role: "narrator"}}}, "unknown role"},
		"an unknown block kind": {
			inference.Request{Messages: []inference.Message{{Role: inference.RoleUser, Content: []inference.Block{{Kind: "hologram"}}}}},
			"unknown kind",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.request.Instructions, c.request.Model = instructions, "m"

			_, err := toParams(c.request)

			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestToParams_OffersEachToolWithItsWholeSchema(t *testing.T) {
	request := inference.Request{
		Instructions: instructions,
		Model:        "some-model",
		Tools: []inference.Tool{{
			Name:        "read_file",
			Description: "Read a file at the change's head.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`),
		}},
	}

	sent := toWire(t, request)

	assert.JSONEq(t, `[{
		"type": "function",
		"name": "read_file",
		"description": "Read a file at the change's head.",
		"strict": false,
		"parameters": {"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}
	}]`, field(t, sent, "tools"))
}

// A tool's output has no flag for failure, so the failure is said in it. The
// model is told again which of its text came beside tool calls.
func TestToParams_SendsToolCallsTheirResultsAndThePhaseOfEachTextBack(t *testing.T) {
	request := inference.Request{
		Instructions: instructions,
		Model:        "some-model",
		Messages: []inference.Message{
			text(inference.RoleUser, "begin"),
			{Role: inference.RoleAssistant, Content: []inference.Block{
				{Kind: inference.BlockText, Text: "reading both"},
				{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-1", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)}},
				{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-2", Name: "finish"}},
			}},
			{Role: inference.RoleUser, Content: []inference.Block{
				{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-1", Content: "package a"}},
				{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-2", Content: "no such tool", IsError: true}},
				{Kind: inference.BlockText, Text: "You have about 1000 tokens left."},
			}},
			text(inference.RoleAssistant, "It compiles."),
		},
	}

	sent := toWire(t, request)

	assert.JSONEq(t, `[`+charter+`,
		{"role": "user", "content": [{"type": "input_text", "text": "begin"}]},
		{"role": "assistant", "content": "reading both", "phase": "commentary"},
		{"type": "function_call", "call_id": "call-1", "name": "read_file", "arguments": "{\"path\":\"a.go\"}"},
		{"type": "function_call", "call_id": "call-2", "name": "finish", "arguments": "{}"},
		{"type": "function_call_output", "call_id": "call-1", "output": [{"type": "input_text", "text": "package a"}]},
		{"type": "function_call_output", "call_id": "call-2", "output": [{"type": "input_text", "text": "Error: no such tool"}]},
		{"role": "user", "content": [{"type": "input_text", "text": "You have about 1000 tokens left."}]},
		{"role": "assistant", "content": "It compiles.", "phase": "final_answer"}
	]`, field(t, sent, "input"))
}

// The endpoint checks that its reasoning comes back exactly as it gave it.
func TestToParams_ReasoningGoesBackExactlyAsItCame(t *testing.T) {
	sealed := inference.Block{Kind: inference.BlockReasoning, Reasoning: inference.Reasoning{Sealed: json.RawMessage(reasoningItem)}}

	sent := toWire(t, inference.Request{Instructions: instructions, Model: "m", Messages: []inference.Message{{Role: inference.RoleAssistant, Content: []inference.Block{sealed}}}})

	assert.Contains(t, field(t, sent, "input"), reasoningItem)
}

func TestToParams_ReasoningThatIsNotThisProvidersIsRefused(t *testing.T) {
	for name, record := range map[string]string{
		"not a record":            `"text"`,
		"another provider's":      `{"signature":"sig-1","thinking":"weighing it"}`,
		"no record whatsoever":    ``,
		"an item that is no such": `{"type":"message"}`,
	} {
		t.Run(name, func(t *testing.T) {
			request := inference.Request{Instructions: instructions, Model: "m", Messages: []inference.Message{{
				Role:    inference.RoleAssistant,
				Content: []inference.Block{{Kind: inference.BlockReasoning, Reasoning: inference.Reasoning{Sealed: json.RawMessage(record)}}},
			}}}

			_, err := toParams(request)

			assert.ErrorContains(t, err, "reasoning block")
		})
	}
}

func TestToParams_AsksForTheEffortItIsGivenAndLeavesItToTheEndpointOtherwise(t *testing.T) {
	request := inference.Request{Instructions: instructions, Model: "m", Effort: "medium"}

	sent := toWire(t, request)
	assert.JSONEq(t, `{"effort": "medium"}`, field(t, sent, "reasoning"))

	request.Effort = ""
	sent = toWire(t, request)
	assert.Empty(t, field(t, sent, "reasoning"))
}

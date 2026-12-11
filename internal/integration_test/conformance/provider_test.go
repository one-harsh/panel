package conformance

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/instruction"
	"github.com/one-harsh/panel/internal/inference/messages"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/rules/settings"
)

func operatorSettings(t *testing.T) settings.Settings {
	t.Helper()
	if os.Getenv("PANEL_CONFORMANCE") == "" {
		t.Skip("set PANEL_CONFORMANCE to run against a real model; it costs money")
	}
	path, err := settings.Locate("", settings.OS{})
	require.NoError(t, err)
	loaded, err := settings.Load(path, settings.OS{})
	require.NoError(t, err)
	return loaded
}

func configuredProvider(t *testing.T) (*messages.Provider, settings.Model) {
	t.Helper()
	operator := operatorSettings(t)
	declared := operator.Providers[operator.Model.Provider]
	require.Equal(t, settings.APIMessages, declared.API)
	provider := messages.New(messages.NewSender(messages.Config{
		BaseURL: declared.BaseURL,
		APIKey:  declared.Credential.Reveal(),
	}), logging.Nop())
	return provider, operator.Model
}

func sharedOpening() string {
	var opening strings.Builder
	// A fresh first line makes this run's opening one no earlier run stored,
	// so the first request is known to store it and the second to reuse it.
	fmt.Fprintf(&opening, "Conformance run %d.\n", time.Now().UnixNano())
	for line := 1; line <= 600; line++ {
		fmt.Fprintf(&opening, "Line %d of the material every persona in this review reads before its own assignment.\n", line)
	}
	return opening.String()
}

func ask(t *testing.T, provider inference.Provider, model settings.Model, opening, assignment string) inference.Usage {
	t.Helper()
	response, err := provider.Complete(t.Context(), inference.Request{
		Model:           model.Name,
		Effort:          model.Effort,
		Instructions:    instruction.Of("You are one of several reviewers, each examining the same material through its own lens."),
		MaxOutputTokens: 512,
		Opening: []inference.Segment{
			{Text: opening, Shared: true},
			{Text: assignment},
		},
		Messages: []inference.Message{{
			Role:    inference.RoleUser,
			Content: []inference.Block{{Kind: inference.BlockText, Text: "Reply with the single word: ready."}},
		}},
	})
	require.NoError(t, err)
	t.Logf("%s: fresh %d, stored %d, reused %d, output %d",
		assignment, response.Usage.InputTokens, response.Usage.CacheWriteTokens, response.Usage.CachedTokens, response.Usage.OutputTokens)
	return response.Usage
}

// Shared inputs, separate reasoning: two personas that share an opening pay
// for it in full once.
func TestConformanceReuse_AnOpeningSharedByTwoPersonasIsPaidForOnce(t *testing.T) {
	provider, model := configuredProvider(t)
	opening := sharedOpening()

	first := ask(t, provider, model, opening, "Your lens is correctness.")
	second := ask(t, provider, model, opening, "Your lens is security.")

	// Endpoints that cache on their own report no writes, so only the reuse is
	// asserted: what the second request reads is the opening, nearly all of
	// what the first one was sent.
	sentFirst := first.InputTokens + first.CachedTokens + first.CacheWriteTokens
	assert.Zero(t, first.CachedTokens, "no earlier run sent this opening")
	assert.GreaterOrEqual(t, second.CachedTokens*10, sentFirst*9, "the second request reuses the opening")
}

// Nothing in the opening is marked shared, so whatever the second turn reuses
// it owes to the mark at the end of the conversation.
func TestConformanceReuse_AToolCallCarriesOnAfterItsResultAndReusesWhatCameBefore(t *testing.T) {
	provider, model := configuredProvider(t)
	readFile := inference.Tool{
		Name:        "read_file",
		Description: "Read a file of the change under review.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
	}
	request := inference.Request{
		Model:           model.Name,
		Effort:          model.Effort,
		MaxOutputTokens: 4096,
		Instructions:    instruction.Of("You examine correctness. Read before you judge."),
		Opening:         []inference.Segment{{Text: sharedOpening()}},
		Tools:           []inference.Tool{readFile},
		Messages: []inference.Message{{
			Role:    inference.RoleUser,
			Content: []inference.Block{{Kind: inference.BlockText, Text: "Read main.go, then say in one sentence whether it compiles."}},
		}},
	}

	calling, err := provider.Complete(t.Context(), request)
	require.NoError(t, err)
	require.Equal(t, inference.StopToolCalls, calling.Stop)

	var results []inference.Block
	reasoning := 0
	for _, block := range calling.Content {
		switch block.Kind {
		case inference.BlockReasoning:
			reasoning++
		case inference.BlockToolCall:
			results = append(results, inference.Block{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{
				CallID:  block.ToolCall.ID,
				Content: "package main\n\nfunc main() {\n\tprintln(1 / 0)\n}\n",
			}})
		}
	}
	require.NotEmpty(t, results, "the model calls the tool")
	t.Logf("reasoning blocks sent back: %d", reasoning)

	request.Messages = append(request.Messages,
		inference.Message{Role: inference.RoleAssistant, Content: calling.Content},
		inference.Message{Role: inference.RoleUser, Content: results},
	)
	answered, err := provider.Complete(t.Context(), request)
	require.NoError(t, err)
	t.Logf("first turn: fresh %d, stored %d, reused %d; second turn: fresh %d, stored %d, reused %d",
		calling.Usage.InputTokens, calling.Usage.CacheWriteTokens, calling.Usage.CachedTokens,
		answered.Usage.InputTokens, answered.Usage.CacheWriteTokens, answered.Usage.CachedTokens)

	sentFirst := calling.Usage.InputTokens + calling.Usage.CachedTokens + calling.Usage.CacheWriteTokens
	assert.GreaterOrEqual(t, answered.Usage.CachedTokens*10, sentFirst*9, "the second turn reuses the first")

	assert.Equal(t, inference.StopFinished, answered.Stop)
	assert.True(t, slices.ContainsFunc(answered.Content, func(block inference.Block) bool {
		return block.Kind == inference.BlockText && strings.TrimSpace(block.Text) != ""
	}), "the model answers once it has read the file")
}

package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

func TestConformanceCodex_Specialist(t *testing.T) {
	if os.Getenv("PANEL_CONFORMANCE") == "" {
		t.Skip("run with task test:conformance RUN=^TestConformanceCodex_")
	}
	const path = "pricing/pricing.go"
	change := review.Change{
		Standing:    review.Standing{Head: "head", MergeBase: "base", Target: "main"},
		Description: "Give orders of ten or more items a 10 percent discount.",
	}
	partition := review.Partition{
		ID: "p1", Lenses: []review.Lens{review.LensCorrectness},
		Hunks:      []review.Hunk{{Path: path, NewStart: 9, NewLines: 9}},
		Assessment: review.Assessment{Questions: []string{"Does Total apply the discount at the promised boundary?"}},
	}
	prepared, err := opening.Prepare(opening.Review{
		Change: change, Plan: review.Plan{Scope: review.ScopeDelta, Partitions: []review.Partition{partition}},
	}, opening.Partition{Plan: partition})
	require.NoError(t, err)
	task, err := prepared.Assignment(review.LensCorrectness)
	require.NoError(t, err)
	reader := repository.NewMockReader(t)
	ctx := t.Context()
	reader.EXPECT().File(ctx, change.Standing.Head, path).Return([]byte(pricingChange), nil).Maybe()
	reader.EXPECT().File(ctx, change.Standing.MergeBase, path).Return([]byte(pricingBase), nil).Maybe()
	specialist := kit.NewSpecialist(reader, change, change.Standing.MergeBase, review.LensCorrectness, partition.ID, "9c0d1e2f3a4b", nil, false, logging.Nop())
	specialist.Reads.Mark(prepared.Shown()...)
	var input strings.Builder
	for _, segment := range prepared.Opening() {
		input.WriteString(segment.Text)
	}
	input.WriteString("\n" + task)
	result, err := codexProbe{t: t, only: []string{"read_file", "record_finding", "finish"}}.Run(ctx, persona.Assignment{Model: "gpt-6.2-sol", Charter: charter.Specialists(), Task: input.String(), Budget: persona.Budget{Tokens: 1000}}, specialist.Box)
	require.NoError(t, err)
	require.True(t, result.RanOut)
	require.True(t, specialist.Box.Finished())
	findings := specialist.Declarations.Declared(t.Context()).Findings
	for _, finding := range findings {
		t.Logf("%s: %s", finding.Severity, finding.Substance.Problem)
	}
	require.True(t, slices.ContainsFunc(findings, func(finding review.Finding) bool {
		return finding.Severity == review.SeverityBlocking && finding.Anchor.Path == path &&
			finding.Anchor.StartLine <= 13 && finding.Anchor.EndLine >= 13 &&
			strings.Contains(finding.Substance.Remedy, ">=")
	}), "expected a blocking finding correcting the discount boundary")
	require.True(t, specialist.Reads.Covers(review.CodeRef{Path: path, StartLine: 13, EndLine: 13, At: review.SideHead}))
}

type codexUsage struct {
	InputTokens, CachedInputTokens, OutputTokens int
}

func (u codexUsage) charged() int {
	return u.InputTokens - u.CachedInputTokens + u.OutputTokens
}

type codexMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params any             `json:"params,omitempty"`
	Result any             `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

type codexProbe struct {
	t    *testing.T
	only []string
}

func (probe codexProbe) Run(ctx context.Context, assignment persona.Assignment, box persona.Toolbox) (persona.Result, error) {
	t := probe.t
	var input strings.Builder
	for _, segment := range assignment.Opening {
		input.WriteString(segment.Text)
	}
	input.WriteString("\n" + assignment.Task)
	process, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(process, "codex", "app-server", "--forced-login-method", "chatgpt")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return persona.Result{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return persona.Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return persona.Result{}, err
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	encoder, decoder := json.NewEncoder(stdin), json.NewDecoder(stdout)
	var writeErr error
	send := func(message codexMessage) { writeErr = encoder.Encode(message) }
	send(codexMessage{ID: json.RawMessage("1"), Method: "initialize", Params: map[string]any{
		"clientInfo":   map[string]string{"name": "panel_conformance", "version": "0"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}})
	var offered []map[string]any
	var names []string
	for _, tool := range box.Definitions() {
		if len(probe.only) > 0 && !slices.Contains(probe.only, tool.Name) {
			continue
		}
		names = append(names, tool.Name)
		offered = append(offered, map[string]any{"type": "function", "name": tool.Name, "description": tool.Description, "inputSchema": tool.InputSchema})
	}
	allowance := assignment.Budget.Tokens
	baseInstructions := assignment.Charter.String()
	if assignment.Lens == review.LensCorrectness {
		const original = "Blocking: wrong for an input the code can receive in use, judged by what it accepts rather than what today's callers happen to pass: a value its parameters and options allow, and neither a check nor a precondition it states excludes, can arrive. Advisory: wrong only for an input the code's own contract excludes, by a check or by a precondition it states, or fragile in a way that has not broken yet."
		const trial = "Mark a defect blocking when the evidence shows that a supported use can lead to a consequence serious enough to delay the change. Explain who is affected and what they stand to lose. If the consequence is minor or the case for delaying the change is uncertain, make it advisory."
		if strings.Count(baseInstructions, original) != 1 {
			return persona.Result{}, errors.New("the correctness charter changed since the experiment was defined")
		}
		baseInstructions = strings.Replace(baseInstructions, original, trial, 1)
	}
	instructions := "Use only the tools provided for this assignment."
	if assignment.Persona == "specialist" {
		instructions += `

Before marking a finding blocking, show how a supported operation or accepted input leads to the failure. Identify the consequence for the people or systems that rely on the behavior, and explain why it warrants holding up this change.

Use the project's documented guarantees, callers, and operating conditions to check your assumptions. Weigh both the likelihood and the consequence. A rare failure can still be blocking.

If the evidence establishes a defect but the consequence is minor, make it advisory. If the behavior is intentional or the evidence doesn't establish a defect, leave it out.`
	}
	var usage codexUsage
	var turns int
	for {
		var message codexMessage
		var params, result json.RawMessage
		message.Params, message.Result = &params, &result
		if writeErr != nil {
			return persona.Result{}, writeErr
		}
		if err := decoder.Decode(&message); err != nil {
			return persona.Result{}, err
		}
		if message.Error != nil {
			return persona.Result{}, fmt.Errorf("App Server: %s", message.Error)
		}
		switch {
		case string(message.ID) == "1" && message.Method == "":
			send(codexMessage{Method: "initialized"})
			send(codexMessage{ID: json.RawMessage("2"), Method: "thread/start", Params: map[string]any{
				"model":     assignment.Model,
				"ephemeral": true, "isolatedDynamicTools": true, "environments": []string{},
				"approvalPolicy": "never", "dynamicTools": offered, "baseInstructions": baseInstructions,
				"developerInstructions": instructions,
			}})
		case string(message.ID) == "2" && message.Method == "":
			var started struct {
				Thread struct{ ID string }
				Model  string
			}
			if err := json.Unmarshal(result, &started); err != nil {
				return persona.Result{}, err
			}
			if started.Thread.ID == "" {
				return persona.Result{}, errors.New("missing thread")
			}
			t.Logf("model: %s", started.Model)
			send(codexMessage{ID: json.RawMessage("3"), Method: "turn/start", Params: map[string]any{
				"threadId": started.Thread.ID, "input": []map[string]string{{"type": "text", "text": input.String()}},
			}})
		case message.Method == "thread/tokenUsage/updated":
			var update struct{ TokenUsage struct{ Total codexUsage } }
			if err := json.Unmarshal(params, &update); err != nil {
				return persona.Result{}, err
			}
			usage = update.TokenUsage.Total
			turns++
			if turns == 1 && assignment.Answered != nil {
				assignment.Answered()
			}
			if turns == 1 {
				t.Logf("%s %s first usage: %d", assignment.Persona, assignment.Lens, usage.charged())
			}
		case message.Method == "item/tool/call":
			var call struct {
				Tool      string
				Arguments json.RawMessage
			}
			if err := json.Unmarshal(params, &call); err != nil {
				return persona.Result{}, err
			}
			if !slices.Contains(names, call.Tool) {
				return persona.Result{}, fmt.Errorf("unexpected tool %s", call.Tool)
			}
			kind, known := box.Kind(call.Tool)
			if !known {
				return persona.Result{}, fmt.Errorf("unknown tool %s", call.Tool)
			}
			var text string
			var toolErr error
			if kind == tools.KindRead && usage.charged() >= allowance {
				toolErr = errors.New("Your budget is spent. Declare what you found and finish.")
			} else {
				text, toolErr = box.Run(ctx, call.Tool, call.Arguments)
			}
			if toolErr != nil {
				text = toolErr.Error()
			}
			if toolErr != nil {
				t.Logf("%s %s: %s", assignment.Lens, call.Tool, text)
			}
			send(codexMessage{ID: message.ID, Result: map[string]any{"success": toolErr == nil, "contentItems": []map[string]string{{"type": "inputText", "text": text}}}})
		case message.Method == "turn/completed":
			var completed struct {
				Turn struct {
					Status string
					Error  json.RawMessage
				}
			}
			if err := json.Unmarshal(params, &completed); err != nil {
				return persona.Result{}, err
			}
			if completed.Turn.Status != "completed" || usage.OutputTokens <= 0 {
				return persona.Result{}, fmt.Errorf("turn %s: %s", completed.Turn.Status, completed.Turn.Error)
			}
			charged := usage.charged()
			t.Logf("%s %s charged %d, allowance %d, overshoot %d", assignment.Persona, assignment.Lens, charged, allowance, max(0, charged-allowance))
			result := persona.Result{Finished: box.Finished(), Turns: turns, Usage: inference.Usage{InputTokens: usage.InputTokens - usage.CachedInputTokens, CachedTokens: usage.CachedInputTokens, OutputTokens: usage.OutputTokens}}
			if !result.Finished {
				result.Shortfall = "the turn ended without a declaration"
			}
			if charged >= allowance {
				result.RanOut = true
				result.Finished = false
				result.Shortfall = "its budget ran out"
			}
			return result, nil
		case message.Method != "" && message.ID != nil:
			return persona.Result{}, fmt.Errorf("unexpected App Server request %s", message.Method)
		}
	}
}

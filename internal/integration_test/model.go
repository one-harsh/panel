package integration_test

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
)

type Turn struct {
	Number  int
	Request inference.Request
}

// A persona left unset is answered by the default, under which any change is
// reviewed clean, so a scenario scripts only the personas it is about: the
// Scout places every block in one partition every lens examines, leaving out
// the blocks its assignment says are unchanged and reviewing any file the
// change marks as generated, each lens finds nothing, and the Synthesizer
// merges nothing. Widen, when given, has the default Scout widen a narrowed
// plan with it as the reason, placing every block.
type Script struct {
	Scout       func(Turn) inference.Response
	Widen       string
	Lens        func(lens review.Lens, partition review.PartitionID, turn Turn) inference.Response
	Synthesizer func(Turn) inference.Response
}

// A model for scenarios, behind the provider's mockery mock. It knows each
// persona by the assignment its first message carries, so it keeps no state
// between requests beyond what it saw.
type Model struct {
	Provider *inference.MockProvider

	mu   sync.Mutex
	seen map[string][]inference.Request
}

var (
	lensAssignment = regexp.MustCompile(`^<assignment lens="([a-z_]+)" partition="(p[0-9]+)"/>$`)
	blockNumber    = regexp.MustCompile(`(?m)^\[(h[0-9]+)\]$`)
	markedFile     = regexp.MustCompile(`(?m)^(.+?): (h[0-9]+(?:, h[0-9]+)*) \(`)
)

const (
	ScoutTask       = `<assignment role="scout"/>`
	SynthesizerTask = `<assignment role="synthesizer"/>`
)

func LensTask(lens review.Lens, partition review.PartitionID) string {
	return `<assignment lens="` + string(lens) + `" partition="` + string(partition) + `"/>`
}

func NewModel(t *testing.T, script Script) *Model {
	t.Helper()
	m := &Model{Provider: inference.NewMockProvider(t), seen: map[string][]inference.Request{}}
	m.Provider.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, request inference.Request) (inference.Response, error) {
		task := request.Messages[0].Content[0].Text
		turn := Turn{Number: 1, Request: request}
		for _, message := range request.Messages {
			if message.Role == inference.RoleAssistant {
				turn.Number++
			}
		}
		m.mu.Lock()
		m.seen[task] = append(m.seen[task], request)
		m.mu.Unlock()

		// The Scout's assignment carries the review's rules when they are
		// not the defaults, so it is known by its role alone.
		scout := strings.HasPrefix(task, `<assignment role="scout"`)
		switch matched := lensAssignment.FindStringSubmatch(task); {
		case scout && script.Scout != nil:
			return script.Scout(turn), nil
		case scout:
			return Call("submit_plan", cleanPlan(request, script.Widen)), nil
		case task == SynthesizerTask && script.Synthesizer != nil:
			return script.Synthesizer(turn), nil
		case task == SynthesizerTask:
			return Call("submit_review", `{"summary":"Nothing to merge."}`), nil
		case matched != nil && script.Lens != nil:
			return script.Lens(review.Lens(matched[1]), review.PartitionID(matched[2]), turn), nil
		case matched != nil:
			return Call("finish", `{}`), nil
		}
		t.Errorf("the model was sent a request with no assignment it knows: %q", task)
		return inference.Response{}, nil
	}).Maybe()
	return m
}

func (m *Model) Requests(task string) []inference.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.seen[task])
}

// The Scout's assignment carries the review's rules and what a narrowed plan
// leaves out, so its requests are found by role.
func (m *Model) ScoutRequests() []inference.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	var requests []inference.Request
	for task, seen := range m.seen {
		if strings.HasPrefix(task, `<assignment role="scout"`) {
			requests = append(requests, seen...)
		}
	}
	return requests
}

func Call(tool, input string) inference.Response {
	return Calls(ToolCall(tool, tool, input))
}

func Calls(calls ...inference.Block) inference.Response {
	return inference.Response{Content: calls, Stop: inference.StopToolCalls, Usage: inference.Usage{InputTokens: 100, OutputTokens: 10}}
}

func ToolCall(id, tool, input string) inference.Block {
	return inference.Block{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: id, Name: tool, Input: json.RawMessage(input)}}
}

// The plan the default Scout submits, read from its own opening, so it holds
// for whatever change a scenario sets up.
func cleanPlan(request inference.Request, widen string) string {
	var shown strings.Builder
	for _, segment := range request.Opening {
		shown.WriteString(segment.Text)
	}
	text := shown.String()
	var numbers []string
	for _, match := range blockNumber.FindAllStringSubmatch(text, -1) {
		numbers = append(numbers, match[1])
	}
	unchanged := map[string]bool{}
	task := request.Messages[0].Content[0].Text
	if _, listed, found := strings.Cut(task, opening.UnchangedLine); found && widen == "" {
		listed, _, _ = strings.Cut(listed, ".")
		for _, number := range strings.Split(listed, ", ") {
			unchanged[number] = true
		}
	}
	var generated []map[string]string
	if start := strings.Index(text, `kind="marked_as_generated">`); start >= 0 {
		listed := text[start:]
		listed = listed[:strings.Index(listed, "</material")]
		// A file the change marks as generated is listed, not shown, so its
		// numbers are found here; reviewing it means placing them too.
		for _, match := range markedFile.FindAllStringSubmatch(listed, -1) {
			generated = append(generated, map[string]string{"path": match[1], "decision": "review"})
			numbers = append(numbers, strings.Split(match[2], ", ")...)
		}
	}
	numbers = slices.DeleteFunc(numbers, func(number string) bool { return unchanged[number] })
	plan, _ := json.Marshal(map[string]any{
		"intent": "The change as written.",
		"widen":  widen,
		"partitions": []map[string]any{{
			"hunks":     numbers,
			"questions": []string{"Does it do what it says?"},
			"lenses":    []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests},
		}},
		"generated": generated,
	})
	return string(plan)
}

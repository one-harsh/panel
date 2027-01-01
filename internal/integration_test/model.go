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
// change marks as generated, each lens finds nothing, each re-check finds that
// every earlier finding still holds, and the Scout that every risk replied on does, and the Synthesizer merges nothing. Widen, when given, has the default Scout widen a narrowed
// plan with it as the reason, placing every block. Risks are those the default Scout raises.
type Script struct {
	Scout       func(Turn) inference.Response
	Widen       string
	Risks       []Risk
	Lens        func(lens review.Lens, partition review.PartitionID, turn Turn) inference.Response
	Recheck     func(lens review.Lens, turn Turn) inference.Response
	Replies     func(Turn) inference.Response
	Answer      func(Turn) inference.Response
	Synthesizer func(Turn) inference.Response
}

type Risk struct {
	Does      string           `json:"does"`
	Kind      string           `json:"kind"`
	Citations []review.CodeRef `json:"citations"`
	Earlier   review.RiskID    `json:"earlier,omitempty"`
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
	lensAssignment    = regexp.MustCompile(`^<assignment lens="([a-z_]+)" partition="(p[0-9]+)"/>$`)
	recheckAssignment = regexp.MustCompile(`^<assignment role="recheck" lens="([a-z_]+)"/>$`)
	earlierFinding    = regexp.MustCompile(`(?m)^<material kind="earlier_finding">\n(\S+) \(`)
	repliedRisk       = regexp.MustCompile(`(?m)^<material kind="risk">\n(\S+)$`)
	blockNumber       = regexp.MustCompile(`(?m)^\[(h[0-9]+)\]$`)
	markedFile        = regexp.MustCompile(`(?m)^(.+?): (h[0-9]+(?:, h[0-9]+)*) \(`)
)

const (
	ScoutTask       = "<assignment role=\"scout\">\n" + opening.OnePartitionLine + "\n</assignment>"
	SynthesizerTask = `<assignment role="synthesizer"/>`
)

func LensTask(lens review.Lens, partition review.PartitionID) string {
	return `<assignment lens="` + string(lens) + `" partition="` + string(partition) + `"/>`
}

func RecheckTask(lens review.Lens) string {
	return `<assignment role="recheck" lens="` + string(lens) + `"/>`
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
		synthesizer := strings.HasPrefix(task, `<assignment role="synthesizer"`)
		switch matched := lensAssignment.FindStringSubmatch(task); {
		case scout && script.Scout != nil:
			return script.Scout(turn), nil
		case scout:
			return Call("submit_plan", cleanPlan(request, script.Widen, script.Risks)), nil
		case task == opening.RepliesTask && script.Replies != nil:
			return script.Replies(turn), nil
		case task == opening.RepliesTask:
			return heldRisks(request), nil
		case task == opening.AnswerTask && script.Answer != nil:
			return script.Answer(turn), nil
		case synthesizer && script.Synthesizer != nil:
			return script.Synthesizer(turn), nil
		case synthesizer:
			return Call("submit_review", `{"summary":"Nothing to merge."}`), nil
		case matched != nil && script.Lens != nil:
			return script.Lens(review.Lens(matched[1]), review.PartitionID(matched[2]), turn), nil
		case matched != nil:
			return Call("finish", `{}`), nil
		}
		switch matched := recheckAssignment.FindStringSubmatch(task); {
		case matched != nil && script.Recheck != nil:
			return script.Recheck(review.Lens(matched[1]), turn), nil
		case matched != nil:
			return Rechecked(turn, nil), nil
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

const StillThere = "It is still there."

// A re-check that answers fixed, citing the lines given, for each finding
// named, holds for every other it was given, and finishes.
func Rechecked(turn Turn, fixed map[review.FindingID]review.CodeRef) inference.Response {
	var calls []inference.Block
	for _, given := range earlierFinding.FindAllStringSubmatch(turn.Request.Opening[len(turn.Request.Opening)-1].Text, -1) {
		answer := map[string]any{"id": given[1], "result": review.RecheckHolds, "reason": StillThere}
		if cited, ok := fixed[review.FindingID(given[1])]; ok {
			answer["result"], answer["reason"], answer["citations"] = review.RecheckFixed, "The code no longer does it.", []review.CodeRef{cited}
		}
		input, _ := json.Marshal(answer)
		calls = append(calls, ToolCall("answer-"+given[1], "recheck_finding", string(input)))
	}
	return Calls(append(calls, ToolCall("finish", "finish", `{}`))...)
}

func heldRisks(request inference.Request) inference.Response {
	var calls []inference.Block
	for _, given := range repliedRisk.FindAllStringSubmatch(request.Opening[0].Text, -1) {
		calls = append(calls, ToolCall("answer-"+given[1], "answer_risk", `{"id":"`+given[1]+`","result":"holds","reason":"Nothing in the repository shows it."}`))
	}
	return Calls(calls...)
}

// The plan the default Scout submits, read from its own opening, so it holds
// for whatever change a scenario sets up.
func cleanPlan(request inference.Request, widen string, risks []Risk) string {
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
		"risks":     append([]Risk{}, risks...),
	})
	return string(plan)
}

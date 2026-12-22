package persona

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/instruction"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

func assignment() Assignment {
	return Assignment{
		Persona:   "specialist",
		Lens:      review.LensCorrectness,
		Partition: "p1",
		Model:     "some-model",
		Charter:   instruction.Of("charter"),
		Opening: []inference.Segment{
			{Text: "shared material", Shared: true},
			{Text: "partition material"},
		},
		Task:          "Examine partition p1.",
		OutputCeiling: 1000,
		Effort:        "medium",
		Budget:        Budget{Tokens: 1_000_000},
	}
}

var definitions = []inference.Tool{
	{Name: "read_file"}, {Name: "search"}, {Name: "record_finding"}, {Name: "finish"},
}

// The box answers for its definitions and kinds; each test says what its
// tools do when run. Finishing is what the finish tool records.
type fixture struct {
	box      *MockToolbox
	provider *inference.MockProvider

	mu       sync.Mutex
	requests []inference.Request
	finished bool
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{box: NewMockToolbox(t), provider: inference.NewMockProvider(t)}
	f.box.EXPECT().Definitions().Return(definitions)
	kinds := map[string]tools.Kind{"read_file": tools.KindRead, "search": tools.KindRead, "record_finding": tools.KindDeclare, "finish": tools.KindDeclare}
	f.box.EXPECT().Kind(mock.Anything).RunAndReturn(func(name string) (tools.Kind, bool) {
		kind, ok := kinds[name]
		return kind, ok
	}).Maybe()
	f.box.EXPECT().Finished().RunAndReturn(func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.finished
	}).Maybe()
	return f
}

func (f *fixture) finishes() {
	f.box.EXPECT().Run(mock.Anything, "finish", mock.Anything).RunAndReturn(func(context.Context, string, json.RawMessage) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.finished = true
		return "Finished.", nil
	}).Maybe()
}

// The persona goes on adding to its conversation after a request is sent, so
// each request is kept as it was at the time.
func (f *fixture) replies(responses ...inference.Response) {
	for _, response := range responses {
		f.provider.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, request inference.Request) (inference.Response, error) {
			f.keep(request)
			return response, nil
		}).Once()
	}
}

func (f *fixture) keep(request inference.Request) {
	kept := request
	kept.Messages = slices.Clone(request.Messages)
	for i := range kept.Messages {
		kept.Messages[i].Content = slices.Clone(kept.Messages[i].Content)
	}
	f.mu.Lock()
	f.requests = append(f.requests, kept)
	f.mu.Unlock()
}

func (f *fixture) run(t *testing.T, a Assignment, transcript Transcript) Result {
	t.Helper()
	result, err := NewRunner(f.provider, transcript, logging.Nop()).Run(t.Context(), a, f.box)
	require.NoError(t, err)
	return result
}

func call(id, name, input string) inference.Block {
	return inference.Block{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: id, Name: name, Input: json.RawMessage(input)}}
}

func text(content string) inference.Block {
	return inference.Block{Kind: inference.BlockText, Text: content}
}

func result(id, content string, isError bool) inference.Block {
	return inference.Block{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: id, Content: content, IsError: isError}}
}

func reply(input int, blocks ...inference.Block) inference.Response {
	stop := inference.StopFinished
	for _, block := range blocks {
		if block.Kind == inference.BlockToolCall {
			stop = inference.StopToolCalls
		}
	}
	return inference.Response{Content: blocks, Stop: stop, Usage: inference.Usage{InputTokens: input, CachedTokens: 7, CacheWriteTokens: 3, OutputTokens: 10}}
}

func lastUser(t *testing.T, request inference.Request) []inference.Block {
	t.Helper()
	last := request.Messages[len(request.Messages)-1]
	require.Equal(t, inference.RoleUser, last.Role)
	return last.Content
}

func texts(blocks []inference.Block) []string {
	var out []string
	for _, block := range blocks {
		if block.Kind == inference.BlockText {
			out = append(out, block.Text)
		}
	}
	return out
}

func TestRun_AnswersEachCallAndEndsWhenThePersonaFinishes(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", json.RawMessage(`{"path":"a.go"}`)).Return("a.go contents", nil).Once()
	f.box.EXPECT().Run(mock.Anything, "search", json.RawMessage(`{"pattern":"x"}`)).Return("", errors.New("a pattern is needed")).Once()
	f.finishes()
	thinking := inference.Block{Kind: inference.BlockReasoning, Reasoning: inference.Reasoning{Summary: "look", Sealed: json.RawMessage(`{"s":1}`)}}
	f.replies(
		reply(100, thinking, call("c1", "read_file", `{"path":"a.go"}`), call("c2", "search", `{"pattern":"x"}`)),
		reply(200, call("c3", "finish", `{}`)),
	)

	got := f.run(t, assignment(), nil)

	assert.Equal(t, Result{
		Finished: true,
		Turns:    2,
		Usage:    inference.Usage{InputTokens: 300, CachedTokens: 14, CacheWriteTokens: 6, OutputTokens: 20},
	}, got)
	require.Len(t, f.requests, 2)
	first := f.requests[0]
	assert.Equal(t, "some-model", first.Model)
	assert.Equal(t, assignment().Charter, first.Instructions)
	assert.Equal(t, assignment().Opening, first.Opening)
	assert.Equal(t, definitions, first.Tools)
	assert.Equal(t, 1000, first.MaxOutputTokens)
	assert.Equal(t, "medium", first.Effort)
	assert.Equal(t, []inference.Message{{Role: inference.RoleUser, Content: []inference.Block{text("Examine partition p1.")}}}, first.Messages)

	// The reply goes back as it came, reasoning included, and its calls are
	// answered in the order they were made.
	assert.Equal(t, []inference.Message{
		{Role: inference.RoleUser, Content: []inference.Block{text("Examine partition p1.")}},
		{Role: inference.RoleAssistant, Content: []inference.Block{thinking, call("c1", "read_file", `{"path":"a.go"}`), call("c2", "search", `{"pattern":"x"}`)}},
		{Role: inference.RoleUser, Content: []inference.Block{result("c1", "a.go contents", false), result("c2", "a pattern is needed", true)}},
	}, f.requests[1].Messages)
}

func TestRun_SaysOnceWhenItsFirstAnswerHasArrived(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("a.go contents", nil).Once()
	f.finishes()
	f.replies(reply(100, call("c1", "read_file", `{"path":"a.go"}`)), reply(100, call("c2", "finish", `{}`)))
	answered := 0
	a := assignment()
	a.Answered = func() { answered++ }

	f.run(t, a, nil)

	assert.Equal(t, 1, answered)
}

func TestRun_DeclarationsRunAfterTheReadsOfTheSameReply(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	var order []string
	ran := func(name string) func(context.Context, string, json.RawMessage) (string, error) {
		return func(context.Context, string, json.RawMessage) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			order = append(order, name)
			return name + " done", nil
		}
	}
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).RunAndReturn(ran("record_finding")).Once()
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(ran("read_file")).Once()
	f.finishes()
	f.replies(
		reply(1, call("c1", "record_finding", `{}`), call("c2", "read_file", `{}`)),
		reply(1, call("c3", "finish", `{}`)),
	)

	f.run(t, assignment(), nil)

	assert.Equal(t, []string{"read_file", "record_finding"}, order)
	assert.Equal(t, []inference.Block{result("c1", "record_finding done", false), result("c2", "read_file done", false)}, lastUser(t, f.requests[1]))
}

func TestRun_ReadsOfOneReplyRunTogether(t *testing.T) {
	f := newFixture(t)
	// Each read waits until both have started, which only happens if they run
	// at the same time.
	var started sync.WaitGroup
	started.Add(2)
	both := make(chan struct{})
	go func() { started.Wait(); close(both) }()
	together := func(context.Context, string, json.RawMessage) (string, error) {
		started.Done()
		select {
		case <-both:
			return "read", nil
		case <-time.After(5 * time.Second):
			return "", errors.New("the other read never started")
		}
	}
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(together).Once()
	f.box.EXPECT().Run(mock.Anything, "search", mock.Anything).RunAndReturn(together).Once()
	f.finishes()
	f.replies(
		reply(1, call("c1", "read_file", `{}`), call("c2", "search", `{}`)),
		reply(1, call("c3", "finish", `{}`)),
	)

	f.run(t, assignment(), nil)

	assert.Equal(t, []inference.Block{result("c1", "read", false), result("c2", "read", false)}, lastUser(t, f.requests[1]))
}

func TestRun_AnUnknownToolOrAPanicFailsOnlyItsOwnCall(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(func(context.Context, string, json.RawMessage) (string, error) {
		panic("boom")
	}).Once()
	f.box.EXPECT().Run(mock.Anything, "search", mock.Anything).Return("found", nil).Once()
	f.finishes()
	f.replies(
		reply(1, call("c1", "write_file", `{}`), call("c2", "read_file", `{}`), call("c3", "search", `{}`)),
		reply(1, call("c4", "finish", `{}`)),
	)

	got := f.run(t, assignment(), nil)

	assert.True(t, got.Finished)
	assert.Equal(t, []inference.Block{
		result("c1", `there is no tool named "write_file"`, true),
		result("c2", "the tool failed unexpectedly and did not complete", true),
		result("c3", "found", false),
	}, lastUser(t, f.requests[1]))
}

func TestRun_ATurnWithoutACallIsRemindedOnceThenFallsShort(t *testing.T) {
	f := newFixture(t)
	f.replies(
		reply(1, text("I think it is fine.")),
		reply(1, text("Still fine.")),
	)

	got := f.run(t, assignment(), nil)

	assert.False(t, got.Finished)
	assert.Equal(t, "it twice ended a turn without calling a tool, and never finished", got.Shortfall)
	assert.Equal(t, 2, got.Turns)
	require.Len(t, f.requests, 2)
	assert.Equal(t, inference.Message{Role: inference.RoleAssistant, Content: []inference.Block{text("I think it is fine.")}}, f.requests[1].Messages[1])
	assert.Equal(t, []string{"Your reply called no tool. Only what you declare through record_finding and finish counts, and you have not finished. " +
		"Declare what you have found, and end your work."}, texts(lastUser(t, f.requests[1])))
}

func TestRun_AnEmptyReplyAddsNothingToTheConversation(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	f.replies(
		reply(1),
		reply(1, call("c1", "finish", `{}`)),
	)

	got := f.run(t, assignment(), nil)

	assert.True(t, got.Finished)
	// A provider rejects an empty assistant message, so the reminder joins the
	// task in the one user message.
	require.Len(t, f.requests[1].Messages, 1)
	reminded := texts(f.requests[1].Messages[0].Content)
	require.Len(t, reminded, 2)
	assert.Equal(t, "Examine partition p1.", reminded[0])
	assert.Contains(t, reminded[1], "Your reply called no tool.")
}

func TestRun_IsToldWhereItsBudgetStandsAsItRunsDown(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil)
	f.finishes()
	a := assignment()
	a.Budget = Budget{Tokens: 1000}
	// Each turn is charged its fresh input, stored input and output: 287 + 3 + 10.
	turn := func(id string) inference.Response { return reply(287, call(id, "read_file", `{}`)) }
	f.replies(turn("c1"), turn("c2"), turn("c3"), turn("c4"), reply(1, call("c5", "finish", `{}`)))

	got := f.run(t, a, nil)

	assert.True(t, got.Finished)
	require.Len(t, f.requests, 5)
	notices := func(i int) []string { return texts(lastUser(t, f.requests[i])) }
	assert.Equal(t, []string{"Examine partition p1."}, notices(0))
	assert.Empty(t, notices(1), "700 of 1000 left: over half")
	assert.Equal(t, []string{"Budget: about 400 tokens remain. When they run out, nothing but record_finding and finish will run, " +
		"so plan what is left of your work and declare as you go."}, notices(2), "past a half")
	assert.Equal(t, []string{"Budget: about 100 tokens remain. When they run out, nothing but record_finding and finish will run, " +
		"so plan what is left of your work and declare as you go."}, notices(3), "past seven eighths, told once")
	assert.Equal(t, []string{"Your budget is spent: from now on, nothing but record_finding and finish will run. " +
		"Declare what you have found, and end your work."}, notices(4))
}

func TestRun_OnceTheBudgetIsSpentReadsAreRefusedAndDeclarationsStillRun(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded as p1-correctness-1.", nil).Once()
	f.finishes()
	a := assignment()
	a.Budget.Tokens = 1
	f.replies(
		reply(1, call("c1", "read_file", `{}`)),
		reply(1, call("c2", "search", `{}`), call("c3", "record_finding", `{}`)),
		reply(1, call("c4", "finish", `{}`)),
	)

	got := f.run(t, a, nil)

	assert.True(t, got.Finished)
	assert.Equal(t, 3, got.Turns, "closing turns are not charged to the budget")
	assert.Equal(t, []inference.Block{
		result("c2", "not run: your budget is spent, and nothing but record_finding and finish will run", true),
		result("c3", "Recorded as p1-correctness-1.", false),
	}, lastUser(t, f.requests[2]))
}

func TestRun_APersonaThatNeverFinishesAfterItsBudgetFallsShort(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil)
	a := assignment()
	a.Budget.Tokens = 1
	declare := func(id string) inference.Response { return reply(1, call(id, "record_finding", `{}`)) }
	f.replies(declare("c1"), declare("c2"), declare("c3"), declare("c4"))

	got := f.run(t, a, nil)

	assert.False(t, got.Finished)
	assert.Equal(t, "its budget ran out before it finished", got.Shortfall)
	assert.True(t, got.RanOut)
	assert.Equal(t, 1+closingTurns, got.Turns)
}

func TestRun_IsToldWhereItsTimeStandsAsItRunsDown(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := start
	// Each read takes three minutes of the persona's ten.
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(func(context.Context, string, json.RawMessage) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(3 * time.Minute)
		return "read", nil
	})
	f.finishes()
	a := assignment()
	a.Budget = Budget{Tokens: 1_000_000, Until: start.Add(10 * time.Minute)}
	read := func(id string) inference.Response { return reply(1, call(id, "read_file", `{}`)) }
	f.replies(read("c1"), read("c2"), read("c3"), read("c4"), reply(1, call("c5", "finish", `{}`)))
	runner := NewRunner(f.provider, nil, logging.Nop())
	runner.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}

	got, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.True(t, got.Finished, "it finishes in a closing turn")
	notices := func(i int) []string { return texts(lastUser(t, f.requests[i])) }
	assert.Empty(t, notices(1), "7 of 10 minutes left: over half")
	assert.Equal(t, []string{"Budget: about 999972 tokens and 4 minutes remain. When either runs out, nothing but record_finding and finish will run, " +
		"so plan what is left of your work and declare as you go."}, notices(2), "past a half")
	assert.Equal(t, []string{"Budget: about 999958 tokens and 1 minute remain. When either runs out, nothing but record_finding and finish will run, " +
		"so plan what is left of your work and declare as you go."}, notices(3), "past seven eighths")
	assert.Equal(t, []string{"Your time is spent: from now on, nothing but record_finding and finish will run. " +
		"Declare what you have found, and end your work."}, notices(4))
}

func TestRun_APersonaWaitedOnIsToldFromWhenOthersWaitThatTheMinutesAreTheirs(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := start
	// Each read takes three minutes; others wait on it from minute 4 of 12.
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(func(context.Context, string, json.RawMessage) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(3 * time.Minute)
		return "read", nil
	})
	f.finishes()
	a := assignment()
	a.Budget = Budget{Tokens: 1_000_000, Until: start.Add(12 * time.Minute), Awaited: start.Add(4 * time.Minute)}
	read := func(id string) inference.Response { return reply(1, call(id, "read_file", `{}`)) }
	f.replies(read("c1"), read("c2"), read("c3"), read("c4"), reply(1, call("c5", "finish", `{}`)))
	runner := NewRunner(f.provider, nil, logging.Nop())
	runner.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}

	_, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	notices := func(i int) []string { return texts(lastUser(t, f.requests[i])) }
	waited := "Budget: about %d tokens remain, and your share of the time is spent: others examining this change " +
		"start only once you declare, so every minute you take now is one less for them. Declare as soon as you can; " +
		"when the tokens or the review's time run out, nothing but record_finding and finish will run."
	assert.Empty(t, notices(1), "minute 3: before others wait, however little of the review's time is left")
	assert.Equal(t, []string{fmt.Sprintf(waited, 999972)}, notices(2), "minute 6: others are waiting")
	assert.Equal(t, []string{fmt.Sprintf(waited, 999958)}, notices(3), "minute 9: over half of what was left after minute 4 is gone")
	assert.Equal(t, []string{"Your time is spent: from now on, nothing but record_finding and finish will run. " +
		"Declare what you have found, and end your work."}, notices(4))
	for i := range f.requests {
		assert.NotContains(t, strings.Join(texts(lastUser(t, f.requests[i])), ""), "minutes remain", "never told the others' minutes as its own")
	}
}

// A token notice sent before others wait never swallows the notice that
// they now are: the point they start waiting is told apart from the bands.
func TestRun_APersonaWaitedOnIsToldOthersWaitAfterATokenNotice(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := start
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(func(context.Context, string, json.RawMessage) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(2 * time.Minute)
		return "read", nil
	})
	f.finishes()
	a := assignment()
	a.Budget = Budget{Tokens: 1_000, Until: start.Add(20 * time.Minute), Awaited: start.Add(4 * time.Minute)}
	f.replies(reply(600, call("c1", "read_file", `{}`)), reply(1, call("c2", "read_file", `{}`)), reply(1, call("c3", "finish", `{}`)))
	runner := NewRunner(f.provider, nil, logging.Nop())
	runner.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}

	_, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	before := strings.Join(texts(lastUser(t, f.requests[1])), "")
	after := strings.Join(texts(lastUser(t, f.requests[2])), "")
	assert.Contains(t, before, "of your share of the time remain", "minute 2: over half its tokens spent, before others wait")
	assert.Contains(t, after, "your share of the time is spent", "minute 4: others now wait, though no new token band was passed")
}

// A persona waited on hears its tokens and its time apart: the point where
// others wait is told once, and every token band spent before it leaves each
// later halving of its time still told.
func TestRun_APersonaWaitedOnHearsItsTimeApartFromItsTokens(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := start
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(func(context.Context, string, json.RawMessage) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(2 * time.Minute)
		return "read", nil
	})
	f.finishes()
	a := assignment()
	// Others wait from minute 4; its time runs out at minute 20.
	a.Budget = Budget{Tokens: 1_000, Until: start.Add(20 * time.Minute), Awaited: start.Add(4 * time.Minute)}
	read := func(id string, tokens int) inference.Response { return reply(tokens, call(id, "read_file", `{}`)) }
	f.replies(read("c1", 900), read("c2", 1), read("c3", 1), read("c4", 1), read("c5", 1), read("c6", 1), read("c7", 1), reply(1, call("c8", "finish", `{}`)))
	runner := NewRunner(f.provider, nil, logging.Nop())
	runner.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}

	_, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	told := func(i int) string { return strings.Join(texts(lastUser(t, f.requests[i])), "") }
	assert.Contains(t, told(1), "of your share of the time remain", "minute 2: every token band at once, before others wait")
	assert.Contains(t, told(2), "your share of the time is spent", "minute 4: others now wait")
	assert.NotContains(t, told(3), "Budget:", "minute 6: told once that others wait, and no halving passed")
	assert.NotContains(t, told(4), "Budget:", "minute 8: more than half of the 16 minutes after minute 4 remain")
	assert.NotContains(t, told(5), "Budget:", "minute 10: still more than half")
	assert.Contains(t, told(6), "your share of the time is spent", "minute 12: half is gone, though no token band remains to pass")
}

func TestRun_APersonaWaitedOnIsToldItsShareOfTheTimeBeforeOthersWait(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil)
	f.finishes()
	a := assignment()
	a.Budget = Budget{Tokens: 1_000, Until: start.Add(20 * time.Minute), Awaited: start.Add(8 * time.Minute)}
	f.replies(reply(600, call("c1", "read_file", `{}`)), reply(1, call("c2", "finish", `{}`)))
	runner := NewRunner(f.provider, nil, logging.Nop())
	runner.now = func() time.Time { return start.Add(time.Minute) }

	_, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.Equal(t, []string{"Budget: about 387 tokens and 7 minutes of your share of the time remain; others examining this change " +
		"start only once you declare. When the tokens run out, nothing but record_finding and finish will run, " +
		"so plan what is left of your work and declare as you go."}, texts(lastUser(t, f.requests[1])))
}

// The review's time runs out as a budget does: the persona is told, may only
// declare, and falls short for the review's time rather than its own budget.
func TestRun_APersonaPastItsTimeClosesAndFallsShortForTheReviewsTime(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil)
	a := assignment()
	a.Budget.Until = time.Now().Add(-time.Second)
	declare := func(id string) inference.Response {
		return reply(1, call(id, "search", `{}`), call(id+"r", "record_finding", `{}`))
	}
	f.replies(declare("c1"), declare("c2"), declare("c3"))

	got := f.run(t, a, nil)

	assert.False(t, got.Finished)
	assert.Equal(t, "the review ran out of time", got.Shortfall)
	assert.Equal(t, closingTurns, got.Turns, "no turn examines past the review's time")
	assert.Contains(t, lastUser(t, f.requests[0]), text("Your time is spent: from now on, nothing but record_finding and finish will run. "+
		"Declare what you have found, and end your work."))
	assert.Contains(t, lastUser(t, f.requests[1]),
		result("c1", "not run: your time is spent, and nothing but record_finding and finish will run", true))
}

func TestRun_APersonaWithinItsTimeExaminesAsEver(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	a := assignment()
	a.Budget.Until = time.Now().Add(time.Hour)
	f.replies(reply(1, call("c1", "finish", `{}`)))

	assert.True(t, f.run(t, a, nil).Finished)
}

func TestRun_AFailedRequestIsAShortfallCarryingTheUsageSoFar(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil)
	f.replies(reply(100, call("c1", "read_file", `{}`)))
	f.provider.EXPECT().Complete(mock.Anything, mock.Anything).
		Return(inference.Response{}, &inference.Error{Kind: inference.ErrorRateLimited, Err: errors.New("slow down")}).Once()

	got := f.run(t, assignment(), nil)

	assert.Equal(t, Result{
		Shortfall: "its model request failed: rate_limited: slow down",
		Turns:     1,
		Usage:     inference.Usage{InputTokens: 100, CachedTokens: 7, CacheWriteTokens: 3, OutputTokens: 10},
	}, got)
}

func TestRun_WhatAFailedRequestSpentIsCountedInTheUsage(t *testing.T) {
	f := newFixture(t)
	f.provider.EXPECT().Complete(mock.Anything, mock.Anything).
		Return(inference.Response{}, &inference.Error{Kind: inference.ErrorTransient, Err: errors.New("dropped"),
			Spent: inference.Usage{InputTokens: 20, CachedTokens: 500, OutputTokens: 30}}).Once()

	got := f.run(t, assignment(), nil)

	assert.Equal(t, inference.Usage{InputTokens: 20, CachedTokens: 500, OutputTokens: 30}, got.Usage)
	assert.Zero(t, got.Turns, "a failed request is no turn")
}

func TestRun_ARefusalOrAReplyPastTheOutputLimitIsAShortfall(t *testing.T) {
	for stop, want := range map[inference.StopReason]string{
		inference.StopRefused:     "its model refused to continue",
		inference.StopOutputLimit: "a reply ran past the output limit of 1000 tokens",
	} {
		t.Run(string(stop), func(t *testing.T) {
			f := newFixture(t)
			response := reply(1, call("c1", "read_file", `{}`))
			response.Stop = stop
			response.Usage.OutputTokens = 1000
			f.replies(response)

			got := f.run(t, assignment(), nil)

			assert.Equal(t, want, got.Shortfall)
			assert.Equal(t, 1, got.Turns)
		})
	}
}

func TestRun_AReplyMayHoldWhatTheAllowanceHasLeftUpToTheCeiling(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Times(2)
	f.finishes()
	a := assignment()
	a.Budget = Budget{Tokens: 1500}
	// Each read is charged 287 + 3 + 10.
	f.replies(reply(287, call("c1", "read_file", `{}`)), reply(287, call("c2", "read_file", `{}`)), reply(1, call("c3", "finish", `{}`)))

	assert.True(t, f.run(t, a, nil).Finished)
	require.Len(t, f.requests, 3)
	assert.Equal(t, 1000, f.requests[0].MaxOutputTokens, "1500 left: the ceiling")
	assert.Equal(t, 1000, f.requests[1].MaxOutputTokens, "1200 left: the ceiling")
	assert.Equal(t, 900, f.requests[2].MaxOutputTokens, "900 left: the allowance")
}

func TestRun_AClosingTurnMayHoldAFixedLimitUpToTheCeiling(t *testing.T) {
	for name, tc := range map[string]struct{ ceiling, limit int }{
		"the fixed limit":    {100_000, closingOutputTokens},
		"a ceiling below it": {1000, 1000},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil).Once()
			f.finishes()
			a := assignment()
			a.OutputCeiling = tc.ceiling
			a.Budget.Tokens = 1
			f.replies(reply(1, call("c1", "record_finding", `{}`)), reply(1, call("c2", "finish", `{}`)))

			assert.True(t, f.run(t, a, nil).Finished)
			require.Len(t, f.requests, 2)
			assert.Equal(t, tc.limit, f.requests[1].MaxOutputTokens)
		})
	}
}

func cutOff(limit int) inference.Response {
	return inference.Response{
		Content: []inference.Block{call("c1", "read_file", `{"pa`)},
		Stop:    inference.StopOutputLimit,
		Usage:   inference.Usage{InputTokens: 10, OutputTokens: limit},
	}
}

func TestRun_AReplyCutOffByTheAllowanceClosesWithoutAShortfall(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	a := assignment()
	a.Budget = Budget{Tokens: 500}
	f.replies(cutOff(500), reply(1, call("c2", "finish", `{}`)))

	got := f.run(t, a, nil)

	assert.True(t, got.Finished)
	assert.Empty(t, got.Shortfall)
	assert.True(t, got.RanOut)
	assert.Equal(t, 2, got.Turns)
	require.Len(t, f.requests, 2)
	assert.Equal(t, 500, f.requests[0].MaxOutputTokens)
	assert.Equal(t, []inference.Message{{Role: inference.RoleUser, Content: []inference.Block{
		text("Examine partition p1."),
		text("Your budget is spent: from now on, nothing but record_finding and finish will run. Declare what you have found, and end your work."),
	}}}, f.requests[1].Messages, "the cut-off reply is dropped, its call never run")
}

func TestRun_AReplyTheProviderStopsShortOfTheLimitIsAShortfall(t *testing.T) {
	for name, budget := range map[string]int{
		"below the ceiling, asked for what the allowance had left": 500,
		"at the ceiling": 5000,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			a := assignment()
			a.Budget = Budget{Tokens: budget}
			f.replies(cutOff(400))

			got := f.run(t, a, nil)

			limit := min(budget, a.OutputCeiling)
			assert.Equal(t, fmt.Sprintf("the provider cut a reply off at 400 tokens, below the output limit of %d", limit), got.Shortfall)
			assert.False(t, got.RanOut)
			assert.Len(t, f.requests, 1, "no allowance lifts a ceiling of the provider's, so nothing is asked again")
		})
	}
}

func TestRun_AClosingReplyCutOffAtItsLimitIsAShortfallNotTheBudgetRunningOut(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil).Once()
	a := assignment()
	a.OutputCeiling = 100_000
	a.Budget.Tokens = 1
	f.replies(reply(1, call("c1", "record_finding", `{}`)), cutOff(closingOutputTokens))

	got := f.run(t, a, nil)

	assert.Equal(t, fmt.Sprintf("a reply ran past the output limit of %d tokens", closingOutputTokens), got.Shortfall)
	require.Len(t, f.requests, 2, "a closing reply cut off is never dropped and asked again")
	assert.Equal(t, closingOutputTokens, f.requests[1].MaxOutputTokens)
}

func TestRun_ACancelledReviewIsAnErrorNotAShortfall(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	f.provider.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, inference.Request) (inference.Response, error) {
		cancel()
		return inference.Response{}, context.Canceled
	}).Once()

	_, err := NewRunner(f.provider, nil, logging.Nop()).Run(ctx, assignment(), f.box)

	assert.ErrorIs(t, err, context.Canceled)
}

func TestRun_RefusesAnAssignmentItCannotStart(t *testing.T) {
	broken := map[string]func(*Assignment){
		"no persona": func(a *Assignment) { a.Persona = "" },
		"no model":   func(a *Assignment) { a.Model = "" },
		"no charter": func(a *Assignment) { a.Charter = instruction.Text{} },
		"no task":    func(a *Assignment) { a.Task = " " },
		"no output":  func(a *Assignment) { a.OutputCeiling = 0 },
		"no tokens":  func(a *Assignment) { a.Budget.Tokens = 0 },
		"a pool but nothing kept alive": func(a *Assignment) {
			a.Pool = NewMockPool(t)
			a.KeepAlive = 0
		},
	}
	for name, breaks := range broken {
		t.Run(name, func(t *testing.T) {
			a := assignment()
			breaks(&a)
			_, err := NewRunner(inference.NewMockProvider(t), nil, logging.Nop()).Run(t.Context(), a, NewMockToolbox(t))
			assert.Error(t, err)
		})
	}
}

func TestRun_RecordsEachTurnInTheTranscript(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("contents", nil).Once()
	f.finishes()
	f.replies(
		reply(5, text("reading"), call("c1", "read_file", `{"path":"a.go"}`)),
		reply(6, call("c2", "finish", `{}`)),
	)
	transcript := NewMockTranscript(t)
	var entries []Entry
	transcript.EXPECT().Record(mock.Anything).RunAndReturn(func(entry Entry) error {
		entries = append(entries, entry)
		return nil
	})
	runner := NewRunner(f.provider, transcript, logging.Nop())
	at := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	runner.now = func() time.Time { return at }

	_, err := runner.Run(t.Context(), assignment(), f.box)
	require.NoError(t, err)

	usage := func(input int) *Usage {
		return &Usage{InputTokens: input, CachedTokens: 7, CacheWriteTokens: 3, OutputTokens: 10}
	}
	who := Entry{At: at, Persona: "specialist", Lens: review.LensCorrectness, Partition: "p1"}
	with := func(entry Entry) Entry {
		entry.At, entry.Persona, entry.Lens, entry.Partition = who.At, who.Persona, who.Lens, who.Partition
		return entry
	}
	assert.Equal(t, []Entry{
		with(Entry{Event: EventStart, Model: "some-model", Charter: "charter", Opening: []string{"shared material", "partition material"}, Tools: []string{"read_file", "search", "record_finding", "finish"}}),
		with(Entry{Event: EventSent, Turn: 1, Blocks: []Block{{Kind: inference.BlockText, Text: "Examine partition p1."}}}),
		with(Entry{Event: EventReceived, Turn: 1, Stop: inference.StopToolCalls, Usage: usage(5), Blocks: []Block{
			{Kind: inference.BlockText, Text: "reading"},
			{Kind: inference.BlockToolCall, CallID: "c1", Tool: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)},
		}}),
		with(Entry{Event: EventSent, Turn: 2, Blocks: []Block{{Kind: inference.BlockToolResult, CallID: "c1", Text: "contents"}}}),
		with(Entry{Event: EventReceived, Turn: 2, Stop: inference.StopToolCalls, Usage: usage(6), Blocks: []Block{
			{Kind: inference.BlockToolCall, CallID: "c2", Tool: "finish", Input: json.RawMessage(`{}`)},
		}}),
		with(Entry{Event: EventEnd, Finished: true, Usage: &Usage{InputTokens: 11, CachedTokens: 14, CacheWriteTokens: 6, OutputTokens: 20}}),
	}, entries)
}

func TestRun_AFailingTranscriptDoesNotStopThePersona(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	f.replies(reply(1, call("c1", "finish", `{}`)))
	transcript := NewMockTranscript(t)
	transcript.EXPECT().Record(mock.Anything).Return(errors.New("disk full"))

	got := f.run(t, assignment(), transcript)

	assert.True(t, got.Finished)
}

func pooled(t *testing.T, tokens int) (Assignment, *MockPool) {
	pool := NewMockPool(t)
	a := assignment()
	a.Budget = Budget{Tokens: tokens}
	a.Pool = pool
	a.KeepAlive = 4 * time.Minute
	return a, pool
}

func granting(grants ...Grant) <-chan Grant {
	ch := make(chan Grant, len(grants))
	for _, grant := range grants {
		ch <- grant
	}
	return ch
}

func noGrant() <-chan Grant {
	ch := make(chan Grant)
	close(ch)
	return ch
}

// Personas share inputs, never reasoning: a persona whose budget is spent
// waits for more rather than closing, and is told how much it was given,
// never whose it was.
func TestRun_APersonaWithAPoolWaitsForMoreAndExaminesOnWithIt(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Times(2)
	f.finishes()
	// Each read is charged 287 + 3 + 10; the finish 1 + 3 + 10.
	a, pool := pooled(t, 300)
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 1000})).Once()
	pool.EXPECT().Return(1000 - 314).Once()
	f.replies(reply(287, call("c1", "read_file", `{}`)), reply(287, call("c2", "read_file", `{}`)), reply(1, call("c3", "finish", `{}`)))

	got := f.run(t, a, nil)

	assert.True(t, got.Finished)
	require.Len(t, f.requests, 3)
	assert.Equal(t, []inference.Block{result("c1", "read", false), text("You have been given about 1000 more tokens.")},
		lastUser(t, f.requests[1]))
	assert.Equal(t, []inference.Block{result("c2", "read", false)}, lastUser(t, f.requests[2]), "reads run on what it was given")
}

func TestRun_AGrantRaisesTheNextReplysLimit(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.finishes()
	a, pool := pooled(t, 300)
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 1000})).Once()
	pool.EXPECT().Return(1000 - 14).Once()
	f.replies(reply(287, call("c1", "read_file", `{}`)), reply(1, call("c2", "finish", `{}`)))

	assert.True(t, f.run(t, a, nil).Finished)
	require.Len(t, f.requests, 2)
	assert.Equal(t, 300, f.requests[0].MaxOutputTokens)
	assert.Equal(t, 1000, f.requests[1].MaxOutputTokens)
}

func TestRun_ALensCutOffByTheAllowanceWaitsForMoreAndGoesOn(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	a, pool := pooled(t, 300)
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 1000})).Once()
	// 10 + 300 charged against 300 leaves 10 owed, so 990 is given.
	pool.EXPECT().Return(990 - 14).Once()
	f.replies(cutOff(300), reply(1, call("c2", "finish", `{}`)))

	got := f.run(t, a, nil)

	assert.True(t, got.Finished)
	assert.Empty(t, got.Shortfall)
	require.Len(t, f.requests, 2)
	assert.Equal(t, 990, f.requests[1].MaxOutputTokens)
	assert.Equal(t, []inference.Message{{Role: inference.RoleUser, Content: []inference.Block{
		text("Examine partition p1."), text("You have been given about 990 more tokens."),
	}}}, f.requests[1].Messages, "the cut-off reply is dropped, its call never run")
}

func TestRun_APersonaGivenNoMoreClosesAsItsBudgetIsSpent(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil)
	a, pool := pooled(t, 300)
	pool.EXPECT().Wait(mock.Anything).Return(noGrant()).Once()
	declare := func(id string) inference.Response { return reply(1, call(id, "record_finding", `{}`)) }
	f.replies(reply(287, call("c1", "read_file", `{}`)), declare("c2"), declare("c3"), declare("c4"))

	got := f.run(t, a, nil)

	assert.False(t, got.Finished)
	assert.Equal(t, "its budget ran out before it finished", got.Shortfall)
	assert.Contains(t, lastUser(t, f.requests[1]), text("Your budget is spent: from now on, nothing but record_finding and finish will run. "+
		"Declare what you have found, and end your work."))
}

func TestRun_APersonaStillWaitingWhenTheReviewsTimeIsUpFallsShortForTheTime(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil)
	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := start
	a, pool := pooled(t, 300)
	a.Budget.Until = start.Add(10 * time.Minute)
	pool.EXPECT().Wait(mock.Anything).RunAndReturn(func(context.Context) <-chan Grant {
		mu.Lock()
		defer mu.Unlock()
		clock = a.Budget.Until
		return noGrant()
	}).Once()
	declare := func(id string) inference.Response { return reply(1, call(id, "record_finding", `{}`)) }
	f.replies(reply(287, call("c1", "read_file", `{}`)), declare("c2"), declare("c3"), declare("c4"))
	runner := NewRunner(f.provider, nil, logging.Nop())
	runner.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}

	got, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.Equal(t, "the review ran out of time", got.Shortfall)
	assert.Len(t, f.requests, 1+closingTurns, "no keep-alive goes out once the pool has answered, though one was due")
	assert.Contains(t, lastUser(t, f.requests[1]), text("Your time is spent: from now on, nothing but record_finding and finish will run. "+
		"Declare what you have found, and end your work."))
}

// A keep-alive is no turn: its reply adds nothing to the conversation, and it
// is charged to the persona's usage but never to what it may spend.
func TestRun_AWaitingPersonaKeepsWhatWasStoredForItAlive(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.finishes()
	a, pool := pooled(t, 300)
	grants := make(chan Grant, 1)
	pool.EXPECT().Wait(mock.Anything).Return(grants).Once()
	pool.EXPECT().Return(1000 - 14).Once()
	f.replies(reply(287, call("c1", "read_file", `{}`)))
	f.provider.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, request inference.Request) (inference.Response, error) {
		f.keep(request)
		grants <- Grant{Tokens: 1000}
		return inference.Response{
			Content: []inference.Block{{Kind: inference.BlockReasoning, Text: "In"}},
			Stop:    inference.StopOutputLimit,
			Usage:   inference.Usage{InputTokens: 80, CachedTokens: 290, OutputTokens: 1},
		}, nil
	}).Once()
	f.replies(reply(1, call("c2", "finish", `{}`)))
	runner := NewRunner(f.provider, nil, logging.Nop())
	at := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	runner.now = func() time.Time { return at }
	var delays []time.Duration
	tick := make(chan time.Time, 1)
	tick <- at
	runner.after = func(delay time.Duration) <-chan time.Time {
		delays = append(delays, delay)
		return tick
	}

	got, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.True(t, got.Finished)
	require.Len(t, f.requests, 3)
	assert.Equal(t, a.KeepAlive, delays[0], "measured from the last request")
	kept := f.requests[1]
	assert.Equal(t, 1, kept.MaxOutputTokens)
	assert.Equal(t, []inference.Block{result("c1", "read", false)}, lastUser(t, kept), "sent from the conversation as it stands")
	assert.Len(t, f.requests[2].Messages, len(kept.Messages), "its reply is thrown away")
	assert.Equal(t, 2, got.Turns)
	assert.Equal(t, inference.Usage{InputTokens: 287 + 80 + 1, CachedTokens: 7 + 290 + 7, CacheWriteTokens: 3 + 3, OutputTokens: 10 + 1 + 10}, got.Usage)
}

func TestRun_APersonaThatEndsGivesBackWhatItDidNotSpend(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	a, pool := pooled(t, 1000)
	pool.EXPECT().Return(1000 - 14).Once()
	f.replies(reply(1, call("c1", "finish", `{}`)))

	assert.True(t, f.run(t, a, nil).Finished)
}

// A runner whose clock moves only when a timer it set fires: each timer
// fires at once, moving the clock to when it was due, unless never says it
// should not fire.
func steppedRunner(f *fixture, transcript Transcript, start time.Time, never func(time.Duration) bool) (*Runner, *[]time.Duration) {
	var mu sync.Mutex
	clock := start
	var delays []time.Duration
	runner := NewRunner(f.provider, transcript, logging.Nop())
	runner.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}
	runner.after = func(delay time.Duration) <-chan time.Time {
		mu.Lock()
		defer mu.Unlock()
		delays = append(delays, delay)
		if never != nil && never(delay) {
			return nil
		}
		clock = clock.Add(delay)
		fired := make(chan time.Time, 1)
		fired <- clock
		return fired
	}
	return runner, &delays
}

func TestRun_AGrantFirstPaysWhatTheLastTurnChargedPastTheAllowance(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.finishes()
	a, pool := pooled(t, 300)
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 1000})).Once()
	pool.EXPECT().Return(700 - 14).Once()
	// 587 + 3 + 10 charged against 300: 300 past the allowance.
	f.replies(reply(587, call("c1", "read_file", `{}`)), reply(1, call("c2", "finish", `{}`)))

	assert.True(t, f.run(t, a, nil).Finished)
	assert.Equal(t, []inference.Block{result("c1", "read", false), text("You have been given about 700 more tokens.")},
		lastUser(t, f.requests[1]))
}

func TestRun_APersonaStillInDebtAfterAGrantWaitsAgainUntold(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.finishes()
	a, pool := pooled(t, 300)
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 200})).Once()
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 1000})).Once()
	pool.EXPECT().Return(900 - 14).Once()
	f.replies(reply(587, call("c1", "read_file", `{}`)), reply(1, call("c2", "finish", `{}`)))

	assert.True(t, f.run(t, a, nil).Finished)
	assert.Equal(t, []inference.Block{result("c1", "read", false), text("You have been given about 900 more tokens.")},
		lastUser(t, f.requests[1]), "told once, of what is left after the debt")
}

func TestRun_APersonaWhoseTimeIsUpNeverWaits(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil)
	a, pool := pooled(t, 1_000_000)
	a.Budget.Until = time.Now().Add(-time.Second)
	pool.EXPECT().Return(1_000_000).Once()
	declare := func(id string) inference.Response { return reply(1, call(id, "record_finding", `{}`)) }
	f.replies(declare("c1"), declare("c2"), declare("c3"))

	assert.Equal(t, "the review ran out of time", f.run(t, a, nil).Shortfall)
}

func TestRun_APersonaWhoseBudgetAndTimeRunOutInTheSameTurnNeverWaits(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := start
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).RunAndReturn(func(context.Context, string, json.RawMessage) (string, error) {
		clock = start.Add(time.Hour)
		return "read", nil
	}).Once()
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil)
	a, _ := pooled(t, 300)
	a.Budget.Until = start.Add(time.Minute)
	declare := func(id string) inference.Response { return reply(1, call(id, "record_finding", `{}`)) }
	f.replies(reply(287, call("c1", "read_file", `{}`)), declare("c2"), declare("c3"), declare("c4"))
	runner := NewRunner(f.provider, nil, logging.Nop())
	runner.now = func() time.Time { return clock }

	got, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.Equal(t, "its budget ran out before it finished", got.Shortfall)
}

func TestRun_TheReviewsTimeEndsAWait(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil)
	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	a, pool := pooled(t, 300)
	a.Budget.Until = start.Add(10 * time.Minute)
	pool.EXPECT().Wait(mock.Anything).Return(make(chan Grant)).Once()
	declare := func(id string) inference.Response { return reply(1, call(id, "record_finding", `{}`)) }
	f.replies(reply(287, call("c1", "read_file", `{}`)), declare("c2"), declare("c3"), declare("c4"))
	runner, _ := steppedRunner(f, nil, start, func(delay time.Duration) bool { return delay != 10*time.Minute })

	got, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.Equal(t, "the review ran out of time", got.Shortfall)
	assert.Contains(t, lastUser(t, f.requests[1]), text("Your time is spent: from now on, nothing but record_finding and finish will run. "+
		"Declare what you have found, and end your work."))
}

func TestRun_AFailedKeepAliveLeavesThePersonaWaiting(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.finishes()
	a, pool := pooled(t, 300)
	grants := make(chan Grant, 1)
	pool.EXPECT().Wait(mock.Anything).Return(grants).Once()
	pool.EXPECT().Return(1000 - 14).Once()
	f.replies(reply(287, call("c1", "read_file", `{}`)))
	f.provider.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, inference.Request) (inference.Response, error) {
		grants <- Grant{Tokens: 1000}
		return inference.Response{}, errors.New("the provider is overloaded")
	}).Once()
	f.replies(reply(1, call("c2", "finish", `{}`)))
	runner, _ := steppedRunner(f, nil, time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), nil)

	got, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.True(t, got.Finished)
	assert.Equal(t, 2, got.Turns)
	assert.Equal(t, 287+1, got.Usage.InputTokens, "a failed keep-alive charges nothing")
}

func TestRun_ACancelledWaitIsAnError(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	a, pool := pooled(t, 300)
	ctx, cancel := context.WithCancel(t.Context())
	pool.EXPECT().Wait(mock.Anything).RunAndReturn(func(context.Context) <-chan Grant {
		cancel()
		return make(chan Grant)
	}).Once()
	f.replies(reply(287, call("c1", "read_file", `{}`)))
	runner, _ := steppedRunner(f, nil, time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), func(time.Duration) bool { return true })

	_, err := runner.Run(ctx, a, f.box)

	assert.ErrorIs(t, err, context.Canceled)
}

// A grant is an allowance of its own: it gives its own notices as it runs
// down, keep-alives are timed from the last request whichever it was, and a
// persona that spends a grant waits again.
func TestRun_AGrantRunsDownAsAnyAllowanceAndThePersonaWaitsAgain(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Times(5)
	f.finishes()
	a, pool := pooled(t, 300)
	grants := make(chan Grant, 1)
	pool.EXPECT().Wait(mock.Anything).Return(grants).Once()
	pool.EXPECT().Wait(mock.Anything).Return(noGrant()).Once()
	read := func(id string) inference.Response { return reply(287, call(id, "read_file", `{}`)) }
	keepAlive := func(then func()) {
		f.provider.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, request inference.Request) (inference.Response, error) {
			f.keep(request)
			then()
			return inference.Response{Stop: inference.StopOutputLimit, Usage: inference.Usage{InputTokens: 80, CachedTokens: 290, OutputTokens: 1}}, nil
		}).Once()
	}
	f.replies(read("c1"))
	keepAlive(func() {})
	keepAlive(func() { grants <- Grant{Tokens: 1000} })
	f.replies(read("c2"), read("c3"), read("c4"), read("c5"), reply(1, call("c6", "finish", `{}`)))
	transcript := NewMockTranscript(t)
	var entries []Entry
	transcript.EXPECT().Record(mock.Anything).RunAndReturn(func(entry Entry) error {
		entries = append(entries, entry)
		return nil
	})
	start := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	runner, delays := steppedRunner(f, transcript, start, nil)

	got, err := runner.Run(t.Context(), a, f.box)

	require.NoError(t, err)
	assert.True(t, got.Finished)
	assert.Equal(t, []time.Duration{a.KeepAlive, a.KeepAlive}, *delays, "the second keep-alive is timed from the first")
	require.Len(t, f.requests, 8)
	assert.Equal(t, 1, f.requests[1].MaxOutputTokens)
	assert.Equal(t, 1, f.requests[2].MaxOutputTokens)
	notices := func(i int) []string { return texts(lastUser(t, f.requests[i])) }
	assert.Equal(t, []string{"You have been given about 1000 more tokens."}, notices(3))
	assert.Equal(t, []string{"Budget: about 400 tokens remain. When they run out, nothing but record_finding and finish will run, " +
		"so plan what is left of your work and declare as you go."}, notices(5), "the grant's own notice, past a half")
	assert.Equal(t, []string{"Budget: about 100 tokens remain. When they run out, nothing but record_finding and finish will run, " +
		"so plan what is left of your work and declare as you go."}, notices(6), "past seven eighths")
	assert.Equal(t, []string{"Your budget is spent: from now on, nothing but record_finding and finish will run. " +
		"Declare what you have found, and end your work."}, notices(7), "spent again, given nothing more")
	var kept []Entry
	for _, entry := range entries {
		if entry.Event == EventKeepAlive {
			kept = append(kept, entry)
		}
	}
	require.Len(t, kept, 2)
	assert.Equal(t, &Usage{InputTokens: 80, CachedTokens: 290, OutputTokens: 1}, kept[0].Usage)
	assert.Equal(t, start.Add(a.KeepAlive), kept[0].At)
}

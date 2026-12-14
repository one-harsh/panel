package persona

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/instruction"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	// Enough to overlap slow searches without flooding git.
	maxConcurrentReads = 8
	// Once the budget is spent, a persona gets these turns to declare what it
	// has. They are not charged to the budget: declaring is the way out, and
	// what it found is lost without it.
	closingTurns = 3
	// A turn that calls no tool declares nothing. The first is answered with a
	// reminder; the second ends the persona.
	silentTurns = 2
)

// What a persona may call, and whether it has finished.
type Toolbox interface {
	Definitions() []inference.Tool
	Kind(name string) (tools.Kind, bool)
	Run(ctx context.Context, name string, input json.RawMessage) (string, error)
	Finished() bool
}

type Budget struct {
	// Counts what the provider did not reuse: fresh input, input stored for
	// reuse, and output. Reused input is left out, or every turn would be
	// charged again for the whole conversation before it.
	Tokens int
	// Turns spent examining; the closing turns come after them.
	Turns int
	// When the persona stops examining; zero for no limit. It is checked
	// before each turn, as tokens are, so the closing turns come after it.
	Until time.Time
}

type Assignment struct {
	Persona   string
	Lens      review.Lens
	Partition review.PartitionID
	Model     string
	// Who the persona is, sent where the model takes its instructions. The
	// opening, which carries the material it examines, starts its first
	// message, and the task follows.
	Charter         instruction.Text
	Opening         []inference.Segment
	Task            string
	MaxOutputTokens int
	Effort          string
	Budget          Budget
	// Called once, when the first answer arrives: by then the opening is
	// stored, so personas sharing it can start and reuse it.
	Answered func()
}

func (a Assignment) check() error {
	switch {
	case a.Persona == "":
		return errors.New("persona: an assignment names its persona")
	case a.Model == "":
		return errors.New("persona: an assignment names its model")
	case strings.TrimSpace(a.Charter.String()) == "":
		return errors.New("persona: an assignment carries its charter")
	case strings.TrimSpace(a.Task) == "":
		return errors.New("persona: an assignment carries its task")
	case a.MaxOutputTokens <= 0 || a.Budget.Tokens <= 0 || a.Budget.Turns <= 0:
		return errors.New("persona: an assignment's output limit and budget must be greater than zero")
	}
	return nil
}

type Result struct {
	Finished bool
	// Why the persona ended without finishing; empty when it finished. What it
	// declared before then still counts.
	Shortfall string
	Turns     int
	Usage     inference.Usage
}

type Runner struct {
	provider inference.Provider
	// Nil when the operator has not turned transcripts on.
	transcript Transcript
	logger     *logging.Logger
	now        func() time.Time
}

func NewRunner(provider inference.Provider, transcript Transcript, logger *logging.Logger) *Runner {
	return &Runner{provider: provider, transcript: transcript, logger: logger, now: time.Now}
}

// Run returns an error only for an assignment it cannot start and for a
// cancelled review. Anything else that ends a persona early is a shortfall.
func (r *Runner) Run(ctx context.Context, assignment Assignment, box Toolbox) (Result, error) {
	if err := assignment.check(); err != nil {
		return Result{}, err
	}
	fields := []logging.Field{logging.Persona(assignment.Persona), logging.Model(assignment.Model)}
	if assignment.Lens != "" {
		fields = append(fields, logging.Lens(assignment.Lens))
	}
	if assignment.Partition != "" {
		fields = append(fields, logging.Partition(assignment.Partition))
	}
	ctx = logging.Bind(ctx, fields...)
	run := &run{
		runner:      r,
		assignment:  assignment,
		box:         box,
		definitions: box.Definitions(),
		log:         r.logger.WithContext(ctx),
	}
	return run.execute(ctx)
}

type run struct {
	runner      *Runner
	assignment  Assignment
	box         Toolbox
	definitions []inference.Tool
	log         *logging.BoundLogger

	messages []inference.Message
	// What Panel has added since the last request, for the transcript.
	unsent []inference.Block
	result Result

	examining int
	closing   int
	closed    bool
	// What ran out, and the shortfall it makes, once the persona is closing.
	spentWhat, spentShortfall string
	silent                    int
	announced                 int
	started                   time.Time
}

func (r *run) execute(ctx context.Context) (Result, error) {
	start := r.runner.now()
	r.started = start
	r.record(Entry{
		Event: EventStart, Model: r.assignment.Model, Charter: r.assignment.Charter.String(),
		Opening: openingText(r.assignment.Opening), Tools: r.toolNames(),
	})
	r.say(r.assignment.Task)

	result, err := r.loop(ctx)
	if err != nil {
		return result, err
	}
	r.record(Entry{Event: EventEnd, Finished: result.Finished, Shortfall: result.Shortfall, Usage: usageOf(result.Usage)})
	fields := append(logging.Tokens(result.Usage.InputTokens, result.Usage.CachedTokens, result.Usage.CacheWriteTokens, result.Usage.OutputTokens),
		logging.Turn(result.Turns), logging.Duration(r.runner.now().Sub(start)))
	if result.Finished {
		r.log.Info("persona finished", fields...)
	} else {
		r.log.Warn("persona fell short: "+result.Shortfall, fields...)
	}
	return result, nil
}

func (r *run) loop(ctx context.Context) (Result, error) {
	for {
		if !r.closed {
			if what, shortfall := r.spent(); what != "" {
				r.closed, r.spentWhat, r.spentShortfall = true, what, shortfall
				r.say(fmt.Sprintf("Your %s is spent: from now on, nothing but %s will run. "+
					"Declare what you have found, and end your work.", what, r.declareTools()))
			}
		}
		if r.closed && r.closing == closingTurns {
			return r.shortfall(r.spentShortfall), nil
		}
		if !r.closed {
			r.announce()
		}

		turn := r.result.Turns + 1
		r.record(Entry{Event: EventSent, Turn: turn, Blocks: blocksOf(r.unsent)})
		r.unsent = nil
		response, err := r.runner.provider.Complete(ctx, inference.Request{
			Model:           r.assignment.Model,
			Instructions:    r.assignment.Charter,
			Opening:         r.assignment.Opening,
			Messages:        r.messages,
			Tools:           r.definitions,
			MaxOutputTokens: r.assignment.MaxOutputTokens,
			Effort:          r.assignment.Effort,
		})
		if err != nil {
			if ctx.Err() != nil {
				return r.result, fmt.Errorf("persona %s: %w", r.assignment.Persona, ctx.Err())
			}
			r.log.Error("model request failed", logging.Turn(turn), logging.Error(err))
			return r.shortfall("its model request failed: " + err.Error()), nil
		}
		r.charge(response.Usage)
		if r.result.Turns == 1 && r.assignment.Answered != nil {
			r.assignment.Answered()
		}
		r.record(Entry{Event: EventReceived, Turn: turn, Blocks: blocksOf(response.Content), Stop: response.Stop, Usage: usageOf(response.Usage)})

		switch response.Stop {
		case inference.StopRefused:
			return r.shortfall("its model refused to continue"), nil
		case inference.StopOutputLimit:
			return r.shortfall(fmt.Sprintf("a reply ran past the output limit of %d tokens", r.assignment.MaxOutputTokens)), nil
		}

		// A provider rejects an assistant message with nothing in it.
		if len(response.Content) > 0 {
			r.messages = append(r.messages, inference.Message{Role: inference.RoleAssistant, Content: response.Content})
		}
		calls := toolCalls(response.Content)
		if len(calls) == 0 {
			r.silent++
			if r.silent == silentTurns {
				return r.shortfall("it twice ended a turn without calling a tool, and never finished"), nil
			}
			r.say(fmt.Sprintf("Your reply called no tool. Only what you declare through %s counts, and you have not finished. "+
				"Declare what you have found, and end your work.", r.declareTools()))
			continue
		}

		for _, result := range r.runCalls(ctx, turn, calls) {
			r.add(result)
		}
		if r.box.Finished() {
			r.result.Finished = true
			return r.result, nil
		}
	}
}

func (r *run) charge(usage inference.Usage) {
	r.result.Turns++
	if r.closed {
		r.closing++
	} else {
		r.examining++
	}
	r.result.Usage.InputTokens += usage.InputTokens
	r.result.Usage.CachedTokens += usage.CachedTokens
	r.result.Usage.CacheWriteTokens += usage.CacheWriteTokens
	r.result.Usage.OutputTokens += usage.OutputTokens
}

func (r *run) charged() int {
	return r.result.Usage.InputTokens + r.result.Usage.CacheWriteTokens + r.result.Usage.OutputTokens
}

// The review's deadline is the operator's, so running out of time is its
// own shortfall rather than one of this persona's budget.
func (r *run) spent() (what, shortfall string) {
	budget := r.assignment.Budget
	switch {
	case r.charged() >= budget.Tokens || r.examining >= budget.Turns:
		return "budget", "its budget ran out before it finished"
	case !budget.Until.IsZero() && !r.runner.now().Before(budget.Until):
		return "time", "the review ran out of time"
	}
	return "", ""
}

// A persona is told where it stands each time whichever of tokens, turns or
// time is scarcest passes another halving of what was left: past a half,
// three quarters and seven eighths. That is a few times per persona, more
// often near the end. Its time runs from its own start to the review's
// deadline, so a lens started late is told sooner.
func (r *run) announce() {
	budget := r.assignment.Budget
	tokensLeft, turnsLeft := budget.Tokens-r.charged(), budget.Turns-r.examining
	timed := !budget.Until.IsZero()
	span, timeLeft := budget.Until.Sub(r.started), budget.Until.Sub(r.runner.now())
	band := 0
	for share := 2; band < 3; share *= 2 {
		if tokensLeft*share > budget.Tokens && turnsLeft*share > budget.Turns && (!timed || timeLeft*time.Duration(share) > span) {
			break
		}
		band++
	}
	if band <= r.announced {
		return
	}
	r.announced = band
	if !timed {
		r.say(fmt.Sprintf("Budget: about %d tokens and %d turns remain. When either runs out, nothing but %s will run, "+
			"so plan what is left of your work and declare as you go.", tokensLeft, turnsLeft, r.declareTools()))
		return
	}
	r.say(fmt.Sprintf("Budget: about %d tokens, %d turns and %s remain. When any runs out, nothing but %s will run, "+
		"so plan what is left of your work and declare as you go.", tokensLeft, turnsLeft, minutes(timeLeft), r.declareTools()))
}

func minutes(left time.Duration) string {
	switch whole := int(left / time.Minute); {
	case whole < 1:
		return "less than a minute"
	case whole == 1:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", whole)
	}
}

func (r *run) shortfall(reason string) Result {
	r.result.Shortfall = reason
	return r.result
}

// Harness text joins the newest user message, so turns keep alternating.
// That message is unsent, and what earlier requests stored for reuse stays as
// it was, except after an empty reply, which adds no message of its own.
func (r *run) say(text string) {
	r.add(inference.Block{Kind: inference.BlockText, Text: text})
}

func (r *run) add(block inference.Block) {
	r.unsent = append(r.unsent, block)
	if n := len(r.messages); n > 0 && r.messages[n-1].Role == inference.RoleUser {
		r.messages[n-1].Content = append(r.messages[n-1].Content, block)
		return
	}
	r.messages = append(r.messages, inference.Message{Role: inference.RoleUser, Content: []inference.Block{block}})
}

// Reads run together, then declarations in the order asked, so a finding may
// cite what a read in the same reply returned. Results go back in the order
// the calls were made.
func (r *run) runCalls(ctx context.Context, turn int, calls []inference.ToolCall) []inference.Block {
	results := make([]inference.Block, len(calls))
	var reads, declares []int
	for i, call := range calls {
		kind, known := r.box.Kind(call.Name)
		switch {
		case !known:
			results[i] = failed(call, fmt.Sprintf("there is no tool named %q", call.Name))
		case kind == tools.KindRead && r.closed:
			results[i] = failed(call, fmt.Sprintf("not run: your %s is spent, and nothing but %s will run", r.spentWhat, r.declareTools()))
		case kind == tools.KindRead:
			reads = append(reads, i)
		default:
			declares = append(declares, i)
		}
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, maxConcurrentReads)
	for _, i := range reads {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			results[i] = r.call(ctx, turn, calls[i])
		}()
	}
	wg.Wait()
	for _, i := range declares {
		results[i] = r.call(ctx, turn, calls[i])
	}
	return results
}

func (r *run) call(ctx context.Context, turn int, call inference.ToolCall) (result inference.Block) {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.log.Error("tool panicked", logging.Tool(call.Name), logging.Turn(turn),
				logging.Error(fmt.Errorf("%v\n%s", recovered, debug.Stack())))
			result = failed(call, "the tool failed unexpectedly and did not complete")
		}
	}()
	out, err := r.box.Run(ctx, call.Name, call.Input)
	if err != nil {
		return failed(call, err.Error())
	}
	return inference.Block{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: call.ID, Content: out}}
}

func failed(call inference.ToolCall, message string) inference.Block {
	return inference.Block{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: call.ID, Content: message, IsError: true}}
}

func toolCalls(content []inference.Block) []inference.ToolCall {
	var calls []inference.ToolCall
	for _, block := range content {
		if block.Kind == inference.BlockToolCall {
			calls = append(calls, block.ToolCall)
		}
	}
	return calls
}

func (r *run) toolNames() []string {
	names := make([]string, 0, len(r.definitions))
	for _, definition := range r.definitions {
		names = append(names, definition.Name)
	}
	return names
}

func (r *run) declareTools() string {
	var names []string
	for _, definition := range r.definitions {
		if kind, _ := r.box.Kind(definition.Name); kind == tools.KindDeclare {
			names = append(names, definition.Name)
		}
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (r *run) record(entry Entry) {
	if r.runner.transcript == nil {
		return
	}
	entry.At = r.runner.now()
	entry.Persona = r.assignment.Persona
	entry.Lens = r.assignment.Lens
	entry.Partition = r.assignment.Partition
	// A transcript is for whoever tunes the charters; a review never depends
	// on it, so a failure to write one is logged and the review goes on.
	if err := r.runner.transcript.Record(entry); err != nil {
		r.log.Warn("transcript entry not written", logging.Error(err))
	}
}

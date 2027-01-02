package kit

import (
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/tools"
	"github.com/one-harsh/panel/internal/tools/declare"
	"github.com/one-harsh/panel/internal/tools/files"
	"github.com/one-harsh/panel/internal/tools/history"
)

type Specialist struct {
	Box *tools.Box
	// Material given in the opening is marked here before the persona runs,
	// so that it counts as read.
	Reads        *tools.Reads
	Declarations *declare.Toolset
}

type Scout struct {
	Box      *tools.Box
	Planning *declare.Planning
}

// The Scout reads with the lenses' tools, to find what each part depends on,
// and declares only a plan: it raises no findings, so a lens is given
// questions to examine, never a conclusion to agree with.
func NewScout(reader repository.Reader, trees tools.Trees, hunks map[string][]review.Hunk, mapped tools.Blocks, excluded, marked []review.Exclusion, applied rules.Rules, scoping declare.Scoping, logger *logging.Logger) Scout {
	reads := tools.NewReads()
	tree := files.New(reader, trees, reads)
	past := history.New(reader, trees, reads)
	planning := declare.NewPlanning(reader, trees, hunks, mapped, excluded, marked, applied, scoping, logger)
	offered := readTools(tree, past)
	if len(mapped) > 0 {
		offered = append(offered, past.ReadBlocks(mapped))
	}
	return Scout{
		Box:      tools.NewBox(append(offered, planning.SubmitPlan()), planning.Finished),
		Planning: planning,
	}
}

func readTools(tree *files.Toolset, past *history.Toolset) []tools.Tool {
	return []tools.Tool{
		tree.ReadFile(),
		tree.Search(),
		tree.ListDirectory(),
		tree.FindFiles(),
		past.FileHistory(),
		past.Diff(),
		past.Blame(),
		past.ShowCommit(),
	}
}

type Replies struct {
	Box     *tools.Box
	Reads   *tools.Reads
	Answers *declare.RiskAnswers
}

// The Scout when it answers replies on its risks: it reads, and answers for
// the risks it was given alone.
func NewReplies(reader repository.Reader, change review.Change, base review.Revision, hunks []review.Hunk, shown map[review.RiskID]int, logger *logging.Logger) Replies {
	reads := tools.NewReads()
	trees := tools.Trees{Standing: change.Standing, Base: base}
	answers := declare.NewRiskAnswers(reader, trees, reads, change, hunks, shown, logger)
	return Replies{
		Box:     tools.NewBox(append(readTools(files.New(reader, trees, reads), history.New(reader, trees, reads)), answers.AnswerRisk()), answers.Finished),
		Reads:   reads,
		Answers: answers,
	}
}

type Answering struct {
	Box       *tools.Box
	Reads     *tools.Reads
	Answering *declare.Answering
}

// The Scout when it answers a question: it reads, and gives one answer.
func NewAnswering(reader repository.Reader, trees tools.Trees, change review.Change, mapped tools.Blocks, answerID string, lenses []review.Lens, logger *logging.Logger) Answering {
	reads := tools.NewReads()
	past := history.New(reader, trees, reads)
	answering := declare.NewAnswering(reader, trees, reads, change, answerID, lenses, logger)
	offered := readTools(files.New(reader, trees, reads), past)
	if len(mapped) > 0 {
		offered = append(offered, past.ReadBlocks(mapped))
	}
	return Answering{
		Box:       tools.NewBox(append(offered, answering.SubmitAnswer()), answering.Finished),
		Reads:     reads,
		Answering: answering,
	}
}

type Synthesizer struct {
	Box       *tools.Box
	Synthesis *declare.Synthesis
}

// The Synthesizer reads no code: it works from the findings alone, so it can
// only compose what the Specialists found, never add to it.
func NewSynthesizer(earlier, findings, closed []review.Finding, logger *logging.Logger) Synthesizer {
	synthesis := declare.NewSynthesis(earlier, findings, closed, logger)
	return Synthesizer{
		Box:       tools.NewBox([]tools.Tool{synthesis.SubmitReview()}, synthesis.Finished),
		Synthesis: synthesis,
	}
}

// Rechecking says whether the review also re-checks earlier findings.
func NewSpecialist(reader repository.Reader, change review.Change, base review.Revision, lens review.Lens, partition review.PartitionID, reviewID string, taken []review.FindingID, rechecking bool, logger *logging.Logger) Specialist {
	reads := tools.NewReads()
	trees := tools.Trees{Standing: change.Standing, Base: base}
	return specialistWith(reader, trees, reads, declare.New(reader, trees, reads, change, reviewID, taken, logger), lens, partition, rechecking)
}

func NewRecheck(reader repository.Reader, change review.Change, base review.Revision, lens review.Lens, reviewID string, taken []review.FindingID, earlier []declare.Earlier, logger *logging.Logger) Specialist {
	reads := tools.NewReads()
	trees := tools.Trees{Standing: change.Standing, Base: base}
	return specialistWith(reader, trees, reads, declare.NewRecheck(reader, trees, reads, change, reviewID, taken, earlier, logger), lens, "", true)
}

// Every lens on a partition shares one opening, a re-check shares its start,
// and tool definitions are sent ahead of it, so every Specialist of a review
// is given the same list, in the same order.
func specialistWith(reader repository.Reader, trees tools.Trees, reads *tools.Reads, declarations *declare.Toolset, lens review.Lens, partition review.PartitionID, rechecking bool) Specialist {
	tree := files.New(reader, trees, reads)
	past := history.New(reader, trees, reads)
	offered := append(readTools(tree, past), declarations.RecordFinding(lens, partition), declarations.RetractFinding())
	if rechecking {
		offered = append(offered, declarations.RecheckFinding(lens))
	}
	return Specialist{
		Box:          tools.NewBox(append(offered, declarations.Finish()), declarations.Finished),
		Reads:        reads,
		Declarations: declarations,
	}
}

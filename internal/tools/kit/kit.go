package kit

import (
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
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
func NewScout(reader repository.Reader, standing review.Standing, hunks map[string][]review.Hunk, excluded, marked []review.Exclusion, logger *logging.Logger) Scout {
	reads := tools.NewReads()
	tree := files.New(reader, standing, reads)
	past := history.New(reader, standing, reads)
	planning := declare.NewPlanning(reader, standing, hunks, excluded, marked, logger)
	return Scout{
		Box: tools.NewBox([]tools.Tool{
			tree.ReadFile(),
			tree.Search(),
			tree.ListDirectory(),
			tree.FindFiles(),
			past.FileHistory(),
			past.Diff(),
			past.Blame(),
			past.ShowCommit(),
			planning.SubmitPlan(),
		}, planning.Finished),
		Planning: planning,
	}
}

type Synthesizer struct {
	Box       *tools.Box
	Synthesis *declare.Synthesis
}

// The Synthesizer reads no code: it works from the findings alone, so it can
// only compose what the Specialists found, never add to it.
func NewSynthesizer(findings []review.Finding, logger *logging.Logger) Synthesizer {
	synthesis := declare.NewSynthesis(findings, logger)
	return Synthesizer{
		Box:       tools.NewBox([]tools.Tool{synthesis.SubmitReview()}, synthesis.Finished),
		Synthesis: synthesis,
	}
}

// Every lens on a partition shares one opening, and tool definitions are sent
// ahead of it, so every lens is given the same list, in the same order.
func NewSpecialist(reader repository.Reader, change review.Change, lens review.Lens, partition review.PartitionID, logger *logging.Logger) Specialist {
	reads := tools.NewReads()
	tree := files.New(reader, change.Standing, reads)
	past := history.New(reader, change.Standing, reads)
	declarations := declare.New(reads, change, logger)
	return Specialist{
		Box: tools.NewBox([]tools.Tool{
			tree.ReadFile(),
			tree.Search(),
			tree.ListDirectory(),
			tree.FindFiles(),
			past.FileHistory(),
			past.Diff(),
			past.Blame(),
			past.ShowCommit(),
			declarations.RecordFinding(lens, partition),
			declarations.Finish(),
		}, declarations.Finished),
		Reads:        reads,
		Declarations: declarations,
	}
}

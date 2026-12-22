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
	offered := []tools.Tool{
		tree.ReadFile(),
		tree.Search(),
		tree.ListDirectory(),
		tree.FindFiles(),
		past.FileHistory(),
		past.Diff(),
		past.Blame(),
		past.ShowCommit(),
	}
	if len(mapped) > 0 {
		offered = append(offered, past.ReadBlocks(mapped))
	}
	return Scout{
		Box:      tools.NewBox(append(offered, planning.SubmitPlan()), planning.Finished),
		Planning: planning,
	}
}

type Synthesizer struct {
	Box       *tools.Box
	Synthesis *declare.Synthesis
}

// The Synthesizer reads no code: it works from the findings alone, so it can
// only compose what the Specialists found, never add to it.
func NewSynthesizer(earlier, findings []review.Finding, logger *logging.Logger) Synthesizer {
	synthesis := declare.NewSynthesis(earlier, findings, logger)
	return Synthesizer{
		Box:       tools.NewBox([]tools.Tool{synthesis.SubmitReview()}, synthesis.Finished),
		Synthesis: synthesis,
	}
}

// Every lens on a partition shares one opening, and tool definitions are sent
// ahead of it, so every lens is given the same list, in the same order.
func NewSpecialist(reader repository.Reader, change review.Change, base review.Revision, lens review.Lens, partition review.PartitionID, taken []review.FindingID, logger *logging.Logger) Specialist {
	reads := tools.NewReads()
	trees := tools.Trees{Standing: change.Standing, Base: base}
	tree := files.New(reader, trees, reads)
	past := history.New(reader, trees, reads)
	declarations := declare.New(reads, change, taken, logger)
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
			declarations.RetractFinding(),
			declarations.Finish(),
		}, declarations.Finished),
		Reads:        reads,
		Declarations: declarations,
	}
}

package convener

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/kit"
)

type composed struct {
	findings   []review.Finding
	summary    string
	shortfalls []review.Shortfall
	usage      []spent
}

// With no findings there is nothing to merge or summarize, so the
// Synthesizer is not run. When it does not finish, or what it returns fails
// the check, the findings are kept as the Specialists recorded them: only
// the merging is in doubt, and the review is marked incomplete rather than
// approved on a merge Panel cannot vouch for.
func (c *Convener) compose(ctx context.Context, change review.Change, plan review.Plan, findings []review.Finding, spare int, until time.Time) (composed, error) {
	if len(findings) == 0 {
		return composed{}, nil
	}
	unmerged := func(reason string, usage []spent) composed {
		return composed{findings: findings, shortfalls: []review.Shortfall{{Reason: reason}}, usage: usage}
	}

	synthesized, err := opening.PrepareSynthesis(opening.Synthesis{Change: change, Plan: plan, Findings: findings})
	if err != nil {
		return composed{}, fmt.Errorf("convener: %w", err)
	}
	synthesizer := kit.NewSynthesizer(findings, c.logger)
	started := c.now()
	result, err := c.runner.Run(ctx, persona.Assignment{
		Persona:         "synthesizer",
		Model:           c.model.Name,
		Charter:         charter.Synthesizer(),
		Opening:         synthesized.Opening(),
		Task:            synthesized.Assignment(),
		MaxOutputTokens: min(synthesizerOutputTokens+synthesizerOutputPerFinding*len(findings), synthesizerOutputCeiling),
		Effort:          c.model.Effort,
		Budget:          persona.Budget{Tokens: synthesizerTokens + min(synthesizerTokensPerFinding*len(findings), spare), Turns: synthesizerTurns, Until: until},
	}, synthesizer.Box)
	if err != nil {
		return composed{}, fmt.Errorf("convener: %w", err)
	}
	usage := []spent{{persona: "synthesizer", result: result, took: c.now().Sub(started)}}

	reviewed := synthesizer.Synthesis.Reviewed()
	if !reviewed.Finished {
		c.logger.WithContext(ctx).Warn("findings left unmerged: the Synthesizer did not finish")
		return unmerged("the Synthesizer did not finish, so the findings are not merged: "+result.Shortfall, usage), nil
	}
	if err := intact(findings, reviewed.Findings); err != nil {
		c.logger.WithContext(ctx).Error("merged findings do not match those recorded", logging.Error(err))
		return unmerged("the merged findings did not match those recorded, so they are not merged", usage), nil
	}
	return composed{findings: reviewed.Findings, summary: reviewed.Summary, usage: usage}, nil
}

// Checked apart from how merges are built, so a fault there cannot drop or
// soften a finding unseen: every finding recorded appears exactly once, as
// itself or as a merge's member with its own severity and wording, and no
// merge is less severe than a member.
func intact(recorded, reviewed []review.Finding) error {
	byID := map[review.FindingID]review.Finding{}
	for _, finding := range recorded {
		byID[finding.ID] = finding
	}
	seen := map[review.FindingID]bool{}
	see := func(id review.FindingID) error {
		if _, known := byID[id]; !known {
			return fmt.Errorf("%s was never recorded", id)
		}
		if seen[id] {
			return fmt.Errorf("%s appears more than once", id)
		}
		seen[id] = true
		return nil
	}
	for _, finding := range reviewed {
		if len(finding.MergedFrom) == 0 {
			if err := see(finding.ID); err != nil {
				return err
			}
			if !reflect.DeepEqual(finding, byID[finding.ID]) {
				return fmt.Errorf("%s changed without being merged", finding.ID)
			}
			continue
		}
		lead := false
		for _, origin := range finding.MergedFrom {
			if err := see(origin.ID); err != nil {
				return err
			}
			member := byID[origin.ID]
			if origin.Lens != member.Lens || origin.Severity != member.Severity ||
				!reflect.DeepEqual(origin.Anchor, member.Anchor) || origin.Substance != member.Substance {
				return fmt.Errorf("%s does not carry %s as it was recorded", finding.ID, origin.ID)
			}
			if member.Severity == review.SeverityBlocking && finding.Severity != review.SeverityBlocking {
				return fmt.Errorf("%s is less severe than its member %s", finding.ID, origin.ID)
			}
			lead = lead || origin.ID == finding.ID
		}
		if !lead {
			return fmt.Errorf("%s is not one of its own members", finding.ID)
		}
	}
	for id := range byID {
		if !seen[id] {
			return errors.New(string(id) + " was dropped")
		}
	}
	return nil
}

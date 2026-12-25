package declare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

var errRaisesNothing = errors.New("not recorded: a re-check raises no findings; answer for the earlier ones with recheck_finding")

type Earlier struct {
	Finding   review.Finding
	FoundAt   []review.Revision
	Untouched []Untouched
}

type Untouched struct {
	Since   review.Revision
	Changed map[string]bool
}

func NewRecheck(reader repository.Reader, trees tools.Trees, reads *tools.Reads, change review.Change, earlier []Earlier, logger *logging.Logger) *Toolset {
	s := New(reader, trees, reads, change, "", nil, logger)
	s.earlier, s.answers = earlier, map[review.FindingID]review.Recheck{}
	return s
}

// Tool definitions are sent ahead of the opening every Specialist of a review
// shares, so a lens examining a partition beside a re-check is offered this
// too, with no finding it can answer for.
func (s *Toolset) RecheckFinding(lens review.Lens) tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name: "recheck_finding",
			Description: "In a re-check, answer for one earlier finding you were given: holds when its issue is still there, or " +
				"fixed when the change as it now stands removes it, with what makes it so and at least one citation, at the " +
				"change's head, of lines you have read that show it. When it is fixed because a file it rests on was removed, " +
				"name that file in gone instead. Answering again for a finding replaces your answer.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"id":{"type":"string","description":"The earlier finding's id, as the material gives it."},` +
				`"result":{"type":"string","enum":["holds","fixed"]},` +
				`"reason":{"type":"string","description":"What makes it so, in a sentence or two; needed when fixed."},` +
				`"citations":{"type":"array","items":` + citationSchema + `},` +
				`"gone":{"type":"string","description":"The path of a file the finding rests on that the change no longer has."}},` +
				`"required":["id","result"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				ID        review.FindingID     `json:"id"`
				Result    review.RecheckResult `json:"result"`
				Reason    string               `json:"reason"`
				Citations []review.CodeRef     `json:"citations"`
				Gone      string               `json:"gone"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what recheck_finding takes: %w", err)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.finished {
				return "", errFinished
			}
			normalize(args.Citations)
			answer := review.Recheck{Lens: lens, Result: args.Result, Reason: strings.TrimSpace(args.Reason), Citations: args.Citations, At: s.change.Standing.Head}
			if args.Gone != "" {
				answer.Gone = tools.CleanPath(args.Gone)
			}
			if err := s.acceptable(ctx, args.ID, answer); err != nil {
				s.logger.WithContext(ctx).Info("re-check answer refused", logging.Reason(err.Error()))
				return "", fmt.Errorf("not recorded: %w", err)
			}
			s.answers[args.ID] = answer
			s.logger.WithContext(ctx).Info("earlier finding re-checked", logging.Finding(args.ID), logging.Result(answer.Result))
			return fmt.Sprintf("Recorded: %s, %s.", args.ID, answer.Result), nil
		},
	}
}

func (s *Toolset) acceptable(ctx context.Context, id review.FindingID, answer review.Recheck) error {
	given := slices.IndexFunc(s.earlier, func(e Earlier) bool { return e.Finding.ID == id })
	if given < 0 {
		return fmt.Errorf("%q is not an earlier finding you were given to re-check", id)
	}
	// TODO: a lens that finds, over unchanged code, that a finding was never
	// right says why with holds, citing the code that contradicts it. The
	// finding stays open and a reply on its thread shows the doubt to a person,
	// once replies are posted there; no later re-check is shown it.
	if answer.Result != review.RecheckHolds && answer.Result != review.RecheckFixed {
		return fmt.Errorf("result must be holds or fixed, not %q", answer.Result)
	}
	if err := validCitations(answer.Citations); err != nil {
		return err
	}
	if over := overLimits(prose{"reason", answer.Reason, findingWords}); len(over) > 0 {
		return fmt.Errorf("%s. Say it more briefly, then answer again", over[0])
	}
	if answer.Gone != "" && answer.Result != review.RecheckFixed {
		return errors.New("gone says a removed file fixes the issue: answer fixed, or leave gone out")
	}
	if answer.Gone != "" {
		if err := s.checkRemoved(ctx, s.earlier[given], answer.Gone); err != nil {
			return err
		}
	}
	if answer.Result == review.RecheckFixed && answer.Reason == "" {
		return errors.New("say in reason what fixes it")
	}
	if answer.Result == review.RecheckFixed && answer.Gone == "" {
		if !slices.ContainsFunc(answer.Citations, func(c review.CodeRef) bool { return c.At == "" }) {
			return errors.New("an issue is fixed only as the code now stands: cite lines at the change's head that show it")
		}
		for _, head := range s.earlier[given].Untouched {
			if !slices.ContainsFunc(answer.Citations, func(c review.CodeRef) bool { return c.At == "" && head.Changed[c.Path] }) {
				return fmt.Errorf("nothing %s rests on, and nothing you cite at the change's head, has changed since %s, where it was found. If something else that has changed fixes it, cite that; otherwise answer that it holds", id, head.Since)
			}
		}
	}
	unread, slips := s.existing(ctx, s.unread(answer.Citations))
	if len(slips) > 0 {
		return fmt.Errorf("%s. Correct the citation, then answer again", strings.Join(slips, "; "))
	}
	if len(unread) > 0 {
		return fmt.Errorf("you have not read %s. Read them, then answer again", describe(unread))
	}
	return nil
}

// The file must have existed at every head the finding was confirmed at. A
// finding about a deletion rests on a file that was already gone.
func (s *Toolset) checkRemoved(ctx context.Context, earlier Earlier, path string) error {
	if !restsOn(earlier.Finding, path) {
		return fmt.Errorf("%s does not rest on %s", earlier.Finding.ID, path)
	}
	head := s.change.Standing.Head
	if _, err := s.reader.File(ctx, head, path); err == nil {
		return fmt.Errorf("%s is still there at the change's head", path)
	} else if !errors.Is(err, repository.ErrNotFound) {
		return fmt.Errorf("whether %s is gone could not be checked: %w", path, err)
	}
	for _, at := range earlier.FoundAt {
		if _, err := s.reader.File(ctx, at, path); errors.Is(err, repository.ErrNotFound) {
			return fmt.Errorf("%s was already gone at %s, where %s was found, so its absence fixes nothing", path, at, earlier.Finding.ID)
		} else if err != nil {
			return fmt.Errorf("whether %s was there at %s could not be checked, so cite lines at the change's head instead: %w", path, at, err)
		}
		hunks, err := s.reader.Hunks(ctx, at, head)
		if err != nil {
			return fmt.Errorf("whether %s was renamed could not be checked: %w", path, err)
		}
		if renamed := slices.IndexFunc(hunks, func(h review.Hunk) bool { return h.OldPath == path }); renamed >= 0 {
			return fmt.Errorf("%s is now %s, not gone: read it there", path, hunks[renamed].Path)
		}
	}
	return nil
}

func restsOn(finding review.Finding, path string) bool {
	return finding.Anchor.Path == path ||
		slices.ContainsFunc(finding.MergedFrom, func(o review.Origin) bool { return o.Anchor.Path == path }) ||
		slices.ContainsFunc(finding.Citations, func(c review.CodeRef) bool { return c.Path == path })
}

func (s *Toolset) unanswered() []review.Finding {
	var left []review.Finding
	for _, earlier := range s.earlier {
		if _, answered := s.answers[earlier.Finding.ID]; !answered {
			left = append(left, earlier.Finding)
		}
	}
	return left
}

func named(findings []review.Finding) string {
	names := make([]string, len(findings))
	for i, finding := range findings {
		names[i] = fmt.Sprintf("%s (%s)", finding.ID, finding.Severity)
	}
	return strings.Join(names, ", ")
}

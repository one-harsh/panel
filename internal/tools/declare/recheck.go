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

var errRaisesNothing = errors.New("not recorded: a re-check raises no findings; answer for the earlier ones with recheck_finding, and give what remains of a blocking one you withdraw in its remains")

type Earlier struct {
	Finding   review.Finding
	FoundAt   []review.Revision
	Untouched []Untouched
	Replies   []review.Reply
	// From an answer of Panel's to a question, and no finding until confirmed.
	Reported bool
	// Panel reopens its thread with the reason a re-check gives.
	ResolvedByAuthor bool
	// Panel answers the last reply on its thread with that reason.
	Unanswered bool
}

type Untouched struct {
	Since   review.Revision
	Changed map[string]bool
}

func NewRecheck(reader repository.Reader, trees tools.Trees, reads *tools.Reads, change review.Change, reviewID string, taken []review.FindingID, earlier []Earlier, logger *logging.Logger) *Toolset {
	s := New(reader, trees, reads, change, reviewID, taken, logger)
	s.earlier, s.answers = earlier, map[review.FindingID]review.Recheck{}
	s.remains, s.unsupported = map[review.FindingID]review.Finding{}, map[review.FindingID]Unsupported{}
	return s
}

type remaining struct {
	Problem   string           `json:"problem"`
	Impact    string           `json:"impact"`
	Remedy    string           `json:"remedy"`
	Citations []review.CodeRef `json:"citations"`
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
				"name that file in gone instead. Where people replied on it, or commented on the change: withdrawn when what they say shows it was wrong, citing " +
				"lines you have read that bear the reply out, or accepted when the change's author leaves the issue as it is. " +
				"When you withdraw a blocking finding, remains may give one different, smaller issue you met while checking it, " +
				"which becomes an advisory; never the same problem in milder words, since that finding holds. " +
				"Answering again for a finding replaces your answer.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"id":{"type":"string","description":"The earlier finding's id, as the material gives it."},` +
				`"result":{"type":"string","enum":["holds","fixed","withdrawn","accepted"]},` +
				`"reason":{"type":"string","description":"What makes it so, in a sentence or two; needed unless it holds, and with holds too where Panel posts it on the finding's thread."},` +
				`"citations":{"type":"array","items":` + citationSchema + `},` +
				`"gone":{"type":"string","description":"The path of a file the finding rests on that the change no longer has."},` +
				`"concurs":{"type":"boolean","description":"Needed with accepted, and only then: true when the lines you cite show that the author's reason is true and makes the issue harmless as the code is used now, and otherwise false. An acceptance stands either way."},` +
				`"remains":{"type":"object","description":"Only with withdrawn on a blocking finding, and only when there is such an issue.","properties":{` +
				`"problem":{"type":"string","description":"What is wrong and where, in one sentence."},` +
				`"impact":{"type":"string","description":"Why it matters, in a sentence or two."},` +
				`"remedy":{"type":"string","description":"How to fix it, in a sentence or two."},` +
				`"citations":{"type":"array","description":"The lines it rests on, which you have read.","items":` + citationSchema + `}},` +
				`"required":["problem","impact","remedy","citations"],"additionalProperties":false}},` +
				`"required":["id","result"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				ID        review.FindingID     `json:"id"`
				Result    review.RecheckResult `json:"result"`
				Reason    string               `json:"reason"`
				Citations []review.CodeRef     `json:"citations"`
				Gone      string               `json:"gone"`
				Concurs   *bool                `json:"concurs"`
				Remains   *remaining           `json:"remains"`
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
			answer := review.Recheck{Lens: lens, Result: args.Result, Reason: strings.TrimSpace(args.Reason), Citations: args.Citations, Concurs: args.Concurs != nil && *args.Concurs, At: s.change.Standing.Head}
			if args.Gone != "" {
				answer.Gone = tools.CleanPath(args.Gone)
			}
			err := s.acceptable(ctx, args.ID, answer)
			if err == nil && answer.Result == review.RecheckAccepted && args.Concurs == nil {
				err = errors.New("say in concurs whether the lines you cite bear out the author's reason: true or false")
			}
			var remains review.Finding
			if err == nil && args.Remains != nil {
				remains, err = s.remaining(ctx, args.ID, answer, *args.Remains)
			}
			if err != nil {
				s.logger.WithContext(ctx).Info("re-check answer refused", logging.Reason(err.Error()))
				return "", fmt.Errorf("not recorded: %w", err)
			}
			s.answers[args.ID] = answer
			s.logger.WithContext(ctx).Info("earlier finding re-checked", logging.Finding(args.ID), logging.Result(answer.Result))
			delete(s.remains, args.ID)
			if args.Remains != nil {
				s.remains[args.ID] = remains
			}
			// A withdrawal repeated without the issue refused for unread code
			// does not settle that issue.
			if args.Remains != nil || answer.Result != review.RecheckWithdrawn {
				delete(s.unsupported, args.ID)
			}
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
	if s.earlier[given].Reported {
		if err := confirmable(answer); err != nil {
			return err
		}
	} else if err := answerable(answer, s.earlier[given].Replies); err != nil {
		return err
	}
	if answer.Result == review.RecheckHolds && answer.Reason == "" && s.earlier[given].ResolvedByAuthor {
		return errors.New("the change's author resolved its thread, and Panel reopens it with your reason: say in reason why it still holds")
	}
	if answer.Result == review.RecheckHolds && answer.Reason == "" && s.earlier[given].Unanswered {
		return errors.New("the last reply on its thread has no answer yet, and Panel answers it with your reason: say in reason why it still holds")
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
	if answer.Result == review.RecheckFixed && answer.Gone == "" {
		if !slices.ContainsFunc(answer.Citations, func(c review.CodeRef) bool { return c.At == "" }) {
			return errors.New("an issue is fixed only as the code now stands: cite lines at the change's head that show it")
		}
		for _, head := range s.earlier[given].Untouched {
			if !slices.ContainsFunc(answer.Citations, func(c review.CodeRef) bool { return c.At == "" && head.Changed[c.Path] }) {
				otherwise := "otherwise answer that it holds"
				if len(s.earlier[given].Replies) > 0 {
					otherwise += ", or that it is withdrawn if a reply or comment shows it was wrong"
					if s.earlier[given].Finding.Severity == review.SeverityBlocking {
						otherwise += ", with any different, smaller issue you met in remains"
					}
				}
				return fmt.Errorf("nothing %s rests on, and nothing you cite at the change's head, has changed since %s, where it was found. If something else that has changed fixes it, cite that; %s", id, head.Since, otherwise)
			}
		}
	}
	_, err := s.grounded(ctx, answer.Citations)
	return err
}

func (s *Toolset) grounded(ctx context.Context, citations []review.CodeRef) (unread []review.CodeRef, err error) {
	unread, slips := s.existing(ctx, s.unread(citations))
	if len(slips) > 0 {
		return unread, fmt.Errorf("%s. Correct the citation, then answer again", strings.Join(slips, "; "))
	}
	if len(unread) > 0 {
		return unread, fmt.Errorf("you have not read %s. Read them, then answer again", describe(unread))
	}
	return nil, nil
}

// Whether the issue differs from the withdrawn one is the persona's judgement;
// only its form and its evidence can be checked here.
func (s *Toolset) remaining(ctx context.Context, id review.FindingID, answer review.Recheck, issue remaining) (review.Finding, error) {
	given := slices.IndexFunc(s.earlier, func(e Earlier) bool { return e.Finding.ID == id })
	withdrawn := s.earlier[given].Finding
	if answer.Result != review.RecheckWithdrawn || withdrawn.Severity != review.SeverityBlocking || s.earlier[given].Reported {
		return review.Finding{}, errors.New("remains goes only with withdrawn, and only for a blocking finding a review raised: leave it out")
	}
	if len(issue.Citations) == 0 {
		return review.Finding{}, errors.New("cite the lines that what remains rests on")
	}
	finding := review.Finding{
		ID: review.FindingID(s.mint(fmt.Sprintf("recheck-%s-%d", answer.Lens, given+1))), Lens: answer.Lens, Severity: review.SeverityAdvisory,
		Anchor: withdrawn.Anchor, Substance: review.Substance{Problem: issue.Problem, Impact: issue.Impact, Remedy: issue.Remedy},
		Citations: issue.Citations, RemainsOf: id, RaisedAt: answer.At,
	}
	if err := validFinding(finding.Severity, finding.Anchor, issue.Problem, issue.Impact, issue.Remedy, issue.Citations, nil); err != nil {
		return review.Finding{}, err
	}
	if over := overLimits(prose{"problem", issue.Problem, findingWords}, prose{"impact", issue.Impact, findingWords}, prose{"remedy", issue.Remedy, findingWords}); len(over) > 0 {
		return review.Finding{}, fmt.Errorf("%s. Say it more briefly, then answer again", strings.Join(over, "; "))
	}
	normalize(finding.Citations)
	if at := slices.IndexFunc(finding.Citations, func(c review.CodeRef) bool { return c.At == "" }); at >= 0 {
		cited := finding.Citations[at]
		finding.Anchor = review.Anchor{Kind: review.AnchorLines, Path: cited.Path, StartLine: cited.StartLine, EndLine: cited.EndLine}
	}
	unread, err := s.grounded(ctx, finding.Citations)
	if len(unread) > 0 {
		s.unsupported[id] = Unsupported{ID: string(finding.ID), Anchor: finding.Anchor, Severity: finding.Severity, Substance: finding.Substance, Unread: unread}
	}
	if err != nil {
		return review.Finding{}, err
	}
	return finding, nil
}

// Nobody has checked a reported problem yet, so either answer needs evidence.
func confirmable(answer review.Recheck) error {
	switch {
	case answer.Result == review.RecheckHolds && len(answer.Citations) == 0:
		return errors.New("this problem was reported in an answer and never checked: cite the lines that show it, or answer withdrawn")
	case answer.Result == review.RecheckHolds:
	case answer.Result != review.RecheckFixed && answer.Result != review.RecheckWithdrawn:
		return fmt.Errorf("this problem was reported in an answer and never checked: result must be holds, fixed or withdrawn, not %q", answer.Result)
	case answer.Reason == "":
		return errors.New("say in reason what shows that it is not a problem")
	case answer.Result == review.RecheckWithdrawn && len(answer.Citations) == 0:
		return errors.New("cite the lines that show that it is not a problem")
	}
	return nil
}

func answerable(answer review.Recheck, replies []review.Reply) error {
	switch answer.Result {
	case review.RecheckHolds:
	case review.RecheckFixed:
		if answer.Reason == "" {
			return errors.New("say in reason what fixes it")
		}
	case review.RecheckWithdrawn:
		// A finding is withdrawn only when someone's correction checks out, so
		// a lens never takes one back on its own.
		if len(replies) == 0 {
			return errors.New("you were shown no reply or comment that can withdraw it: answer that it holds")
		}
		if answer.Reason == "" || len(answer.Citations) == 0 {
			return errors.New("say in reason what shows the finding was wrong, and cite the lines that show it")
		}
	case review.RecheckAccepted:
		if !slices.ContainsFunc(replies, func(r review.Reply) bool { return r.ByAuthor }) {
			return errors.New("only the change's author can accept it, and you were shown no reply or comment of theirs that can: answer that it holds")
		}
		if answer.Reason == "" {
			return errors.New("say in reason why the author leaves it, and whether that checks out")
		}
		if answer.Concurs && len(answer.Citations) == 0 {
			return errors.New("cite the lines where the author's reason checks out, or answer it false")
		}
	default:
		return fmt.Errorf("result must be holds, fixed, withdrawn or accepted, not %q", answer.Result)
	}
	if answer.Concurs && answer.Result != review.RecheckAccepted {
		return errors.New("concurs goes only with accepted")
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

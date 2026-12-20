package declare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

var errFinished = errors.New("you have already finished; nothing more can be declared")

// A claim resting on code its persona did not read is never a finding, and
// nothing is silently lost: it is kept here, and listed as a shortfall while
// the code it cited stays unread and no finding names it (DL-004, DL-005).
type Unsupported struct {
	ID string
	// A refused correction still replaces the finding it corrected once it
	// is recorded, so the two never stand side by side.
	Corrects review.FindingID
	// A claim recorded again stays until the finding carrying it is
	// retracted, so retracting that finding never drops a concern resting on
	// unread code (DL-005).
	CarriedBy review.FindingID
	Anchor    review.Anchor
	Severity  review.Severity
	Substance review.Substance
	Unread    []review.CodeRef
}

type Declared struct {
	Findings    []review.Finding
	Unsupported []Unsupported
	Finished    bool
}

type Toolset struct {
	reads  *tools.Reads
	change review.Change
	logger *logging.Logger

	mu       sync.Mutex
	declared Declared
	// Count every finding ever recorded and every claim ever refused, so an
	// id is never given twice once one is retracted or replaced.
	recorded int
	refused  int
}

func New(reads *tools.Reads, change review.Change, logger *logging.Logger) *Toolset {
	return &Toolset{reads: reads, change: change, logger: logger}
}

func (s *Toolset) Declared(ctx context.Context) Declared {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A refused claim rests on unread code only while it stays unread: once
	// its persona reads what it cited, it has recorded the finding again or
	// dropped it on reading, and neither loses anything.
	uncarried := slices.DeleteFunc(slices.Clone(s.declared.Unsupported), func(claim Unsupported) bool { return claim.CarriedBy != "" })
	unsupported := slices.DeleteFunc(slices.Clone(uncarried), func(claim Unsupported) bool {
		return !slices.ContainsFunc(claim.Unread, func(ref review.CodeRef) bool { return !s.reads.Covers(ref) })
	})
	if backed := len(uncarried) - len(unsupported); backed > 0 {
		s.logger.WithContext(ctx).Info("refused claims no longer unsupported: their code was read after", logging.Claims(backed))
	}
	return Declared{
		Findings:    slices.Clone(s.declared.Findings),
		Unsupported: unsupported,
		Finished:    s.declared.Finished,
	}
}

func (s *Toolset) Finished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.declared.Finished
}

// The lens and partition come from the persona's assignment, never from the
// model, so a finding cannot claim a lens it was not raised under.
func (s *Toolset) RecordFinding(lens review.Lens, partition review.PartitionID) tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name: "record_finding",
			Description: "Record one finding, with the evidence it rests on: citations of code, quotes from the change's " +
				"description or issues, or both, and at least one of either. Every citation must be code you have read in this " +
				"review, through the material you were given or your read tools; a finding citing code you have not read is not " +
				"recorded. Cite lines on the side you read them: code read at the merge base is cited with at merge_base, and the " +
				"project's notes, read at the base revision, with at base. " +
				"Copy a quote's words exactly from the description or the issue it names. " +
				"A finding that takes the place of one you declared before names it in replaces.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"severity":{"type":"string","enum":["blocking","advisory"]},` +
				`"anchor":{"type":"object","properties":{` +
				`"kind":{"type":"string","enum":["lines","file","change"]},` +
				`"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1}},` +
				`"required":["kind"],"additionalProperties":false},` +
				`"problem":{"type":"string","description":"What is wrong and where, in one sentence; the citations carry the code it rests on."},` +
				`"impact":{"type":"string","description":"Why it matters, in a sentence or two."},` +
				`"remedy":{"type":"string","description":"How to fix it, in a sentence or two."},` +
				`"proposal":{"type":"string","description":"Optionally, the concrete change that fixes it."},` +
				`"citations":{"type":"array","items":{"type":"object","properties":{` +
				`"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1},` +
				`"at":{"type":"string","enum":["head","merge_base","base"],"description":"The side the lines are on; the head when left out."}},` +
				`"required":["path","start_line","end_line"],"additionalProperties":false}},` +
				`"quotes":{"type":"array","items":{"type":"object","properties":{` +
				`"source":{"type":"string","enum":["description","issue"]},` +
				`"reference":{"type":"string","description":"The issue quoted, as the material names it; only for an issue."},` +
				`"text":{"type":"string","description":"The words, copied exactly."}},` +
				`"required":["source","text"],"additionalProperties":false}},` +
				`"replaces":{"type":"string","description":"The id of what this finding takes the place of, and only then: a finding you recorded ` +
				`and are correcting, or a claim refused for code you had not read that you record again now you have read it. What it names leaves ` +
				`the review once this finding is recorded. To take one back without replacing it, use retract_finding."}},` +
				`"required":["severity","anchor","problem","impact","remedy"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Severity  review.Severity  `json:"severity"`
				Anchor    review.Anchor    `json:"anchor"`
				Problem   string           `json:"problem"`
				Impact    string           `json:"impact"`
				Remedy    string           `json:"remedy"`
				Proposal  string           `json:"proposal"`
				Citations []review.CodeRef `json:"citations"`
				Quotes    []review.Quote   `json:"quotes"`
				Replaces  string           `json:"replaces"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what record_finding takes: %w", err)
			}
			if err := validFinding(args.Severity, args.Anchor, args.Problem, args.Impact, args.Remedy, args.Citations, args.Quotes); err != nil {
				return "", err
			}
			// Like a quote copied wrongly, this is a slip in writing, not a
			// claim without evidence, so it is answered and not kept.
			if over := overLimits(
				prose{"problem", args.Problem, findingWords},
				prose{"impact", args.Impact, findingWords},
				prose{"remedy", args.Remedy, findingWords},
			); len(over) > 0 {
				s.logger.WithContext(ctx).Info("finding refused: too long", logging.Problems(len(over)))
				return "", fmt.Errorf("not recorded: %s. Say it more briefly, then record the finding again", strings.Join(over, "; "))
			}
			// A mismatch is a slip in copying text the persona has in front of
			// it, not a claim without evidence, so it is not kept as a refused
			// claim that would make the review incomplete.
			for _, quote := range args.Quotes {
				if err := s.check(quote); err != nil {
					s.logger.WithContext(ctx).Info("finding refused: a quote is not in the change's description or issues")
					return "", err
				}
			}
			substance := review.Substance{Problem: args.Problem, Impact: args.Impact, Remedy: args.Remedy, Proposal: args.Proposal}

			s.mu.Lock()
			defer s.mu.Unlock()
			if s.declared.Finished {
				return "", errFinished
			}
			replacedFinding, replacedClaim := s.find(args.Replaces)
			if args.Replaces != "" && replacedFinding < 0 && replacedClaim < 0 {
				return "", fmt.Errorf("not recorded: none of your findings or refused claims is %q", args.Replaces)
			}
			if args.Anchor.Path != "" {
				args.Anchor.Path = tools.CleanPath(args.Anchor.Path)
			}
			var unread []review.CodeRef
			for _, citation := range args.Citations {
				if !s.reads.Covers(citation) {
					unread = append(unread, citation)
				}
			}
			if len(unread) > 0 {
				s.refused++
				claim := Unsupported{
					ID: fmt.Sprintf("%s-%s-refused-%d", partition, lens, s.refused), Anchor: args.Anchor, Severity: args.Severity,
					Substance: substance, Unread: unread,
				}
				switch {
				case replacedFinding >= 0:
					claim.Corrects = review.FindingID(args.Replaces)
				case replacedClaim >= 0:
					// Refused again, a claim stays one claim, not two.
					claim.Corrects = s.declared.Unsupported[replacedClaim].Corrects
					s.declared.Unsupported = slices.Delete(s.declared.Unsupported, replacedClaim, replacedClaim+1)
				}
				s.declared.Unsupported = append(s.declared.Unsupported, claim)
				s.logger.WithContext(ctx).Info("finding refused: it cites code not read", logging.Claim(claim.ID))
				return "", fmt.Errorf("not recorded, and kept as the refused claim %s: you have not read %s. Read them, then record "+
					"the finding again naming %s in replaces", claim.ID, describe(unread), claim.ID)
			}

			s.recorded++
			id := review.FindingID(fmt.Sprintf("%s-%s-%d", partition, lens, s.recorded))
			for i := range args.Citations {
				args.Citations[i].Path = tools.CleanPath(args.Citations[i].Path)
				// A citation on the head leaves its side out, so each has one
				// spelling, and one written before sides existed still matches.
				if args.Citations[i].At == review.SideHead {
					args.Citations[i].At = ""
				}
			}
			s.declared.Findings = append(s.declared.Findings, review.Finding{
				ID: id, Lens: lens, Severity: args.Severity, Anchor: args.Anchor, Substance: substance,
				Citations: args.Citations, Quotes: args.Quotes,
			})
			// Nothing is silently lost: only what the persona names leaves,
			// never a declaration that merely sits where the new one points.
			switch {
			case replacedFinding >= 0:
				s.declared.Findings = slices.Delete(s.declared.Findings, replacedFinding, replacedFinding+1)
				s.carry(review.FindingID(args.Replaces), id)
				s.logger.WithContext(ctx).Info("finding replaced by its persona", logging.Finding(review.FindingID(args.Replaces)))
				return fmt.Sprintf("Recorded as %s, in place of %s.", id, args.Replaces), nil
			case replacedClaim >= 0:
				corrects := s.declared.Unsupported[replacedClaim].Corrects
				s.declared.Unsupported[replacedClaim].CarriedBy = id
				s.logger.WithContext(ctx).Info("refused claim recorded again by its persona", logging.Claim(args.Replaces))
				if at := slices.IndexFunc(s.declared.Findings, func(f review.Finding) bool { return f.ID == corrects }); corrects != "" && at >= 0 {
					s.declared.Findings = slices.Delete(s.declared.Findings, at, at+1)
					s.carry(corrects, id)
					s.logger.WithContext(ctx).Info("finding replaced by its persona", logging.Finding(corrects))
				}
				return fmt.Sprintf("Recorded as %s, in place of %s.", id, args.Replaces), nil
			}
			return "Recorded as " + string(id) + ".", nil
		},
	}
}

// Retracting is not the closure "withdrawn", which is Panel persuaded on a
// finding's thread; this is a Specialist taking back its own before it finishes.
func (s *Toolset) RetractFinding() tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name:        "retract_finding",
			Description: "Retract a finding you recorded that you now find wrong, saying why. It leaves the review.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"id":{"type":"string","description":"The id record_finding answered with."},` +
				`"reason":{"type":"string","description":"Why the finding is wrong, in a sentence."}},` +
				`"required":["id","reason"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				ID     review.FindingID `json:"id"`
				Reason string           `json:"reason"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what retract_finding takes: %w", err)
			}
			if strings.TrimSpace(args.Reason) == "" {
				return "", errors.New("say why the finding is wrong")
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.declared.Finished {
				return "", errFinished
			}
			// A refused claim is never retracted: dropped unread, it would be
			// a concern nobody checked (DL-005).
			finding, _ := s.find(string(args.ID))
			if finding < 0 {
				return "", fmt.Errorf("none of your findings is recorded as %q", args.ID)
			}
			// What stands when the Specialist first finishes is what it
			// raised, so a retraction before then leaves only this log.
			s.declared.Findings = slices.Delete(s.declared.Findings, finding, finding+1)
			s.logger.WithContext(ctx).Info("finding retracted by its persona", logging.Finding(args.ID), logging.Reason(args.Reason))
			if carried := s.carry(args.ID, ""); carried > 0 {
				s.logger.WithContext(ctx).Info("refused claims count again: the finding carrying them was retracted", logging.Claims(carried))
			}
			return "Retracted " + string(args.ID) + ".", nil
		},
	}
}

func (s *Toolset) find(id string) (finding, claim int) {
	if id == "" {
		return -1, -1
	}
	finding = slices.IndexFunc(s.declared.Findings, func(f review.Finding) bool { return string(f.ID) == id })
	claim = slices.IndexFunc(s.declared.Unsupported, func(c Unsupported) bool { return c.ID == id && c.CarriedBy == "" })
	return finding, claim
}

func (s *Toolset) carry(from, to review.FindingID) int {
	carried := 0
	for i := range s.declared.Unsupported {
		if s.declared.Unsupported[i].CarriedBy == from {
			s.declared.Unsupported[i].CarriedBy = to
			carried++
		}
	}
	return carried
}

func validFinding(severity review.Severity, anchor review.Anchor, problem, impact, remedy string, citations []review.CodeRef, quotes []review.Quote) error {
	if severity != review.SeverityBlocking && severity != review.SeverityAdvisory {
		return fmt.Errorf("severity must be blocking or advisory, not %q", severity)
	}
	switch anchor.Kind {
	case review.AnchorLines:
		if anchor.Path == "" || anchor.StartLine < 1 || anchor.EndLine < anchor.StartLine {
			return errors.New("an anchor on lines needs a path and a start_line no later than its end_line")
		}
	case review.AnchorFile:
		if anchor.Path == "" {
			return errors.New("an anchor on a file needs its path")
		}
	case review.AnchorChange:
	default:
		return fmt.Errorf("an anchor's kind must be lines, file or change, not %q", anchor.Kind)
	}
	if strings.TrimSpace(problem) == "" || strings.TrimSpace(impact) == "" || strings.TrimSpace(remedy) == "" {
		return errors.New("a finding needs its problem, impact and remedy")
	}
	if len(citations) == 0 && len(quotes) == 0 {
		return errors.New("a finding needs evidence: at least one citation of code you have read, or one quote from the description or an issue")
	}
	for _, quote := range quotes {
		switch {
		case quote.Source != review.QuoteDescription && quote.Source != review.QuoteIssue:
			return fmt.Errorf("a quote's source must be description or issue, not %q", quote.Source)
		case quote.Source == review.QuoteIssue && strings.TrimSpace(quote.Reference) == "":
			return errors.New("a quote from an issue names the issue in reference")
		case comparable(quote.Text) == "":
			return errors.New("a quote needs its words")
		}
	}
	for _, citation := range citations {
		if citation.Path == "" || citation.StartLine < 1 || citation.EndLine < citation.StartLine {
			return errors.New("each citation needs a path and a start_line no later than its end_line")
		}
		switch citation.At {
		case "", review.SideHead, review.SideMergeBase, review.SideBase:
		default:
			return fmt.Errorf("a citation's at must be head, merge_base or base, not %q", citation.At)
		}
	}
	return nil
}

func (s *Toolset) check(quote review.Quote) error {
	source, name := s.change.Description, "the description"
	if quote.Source == review.QuoteIssue {
		i := slices.IndexFunc(s.change.Issues, func(issue review.Issue) bool { return issue.Reference == quote.Reference })
		if i < 0 {
			return fmt.Errorf("the change names no issue %q", quote.Reference)
		}
		source, name = s.change.Issues[i].Title+"\n"+s.change.Issues[i].Body, "issue "+quote.Reference
	}
	if !strings.Contains(comparable(source), comparable(quote.Text)) {
		return fmt.Errorf("not recorded: %q is not in %s word for word. Copy its words exactly, then record the finding again", quote.Text, name)
	}
	return nil
}

// Models reflow text and swap quotation marks and dashes when they copy it,
// so those differences are forgiven; the words themselves must match.
var typographic = strings.NewReplacer("\u2018", "'", "\u2019", "'", "\u201c", `"`, "\u201d", `"`,
	"\u2010", "-", "\u2011", "-", "\u2012", "-", "\u2013", "-", "\u2014", "-", "\u2212", "-")

func comparable(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(typographic.Replace(text))), " ")
}

func describe(refs []review.CodeRef) string {
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		part := fmt.Sprintf("%s lines %d–%d", ref.Path, ref.StartLine, ref.EndLine)
		if ref.At == review.SideMergeBase || ref.At == review.SideBase {
			part += " at " + tools.Where(ref.At)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func (s *Toolset) Finish() tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name:        "finish",
			Description: "Declare that your examination is complete. Call it once, last, whether or not you recorded findings.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
		Run: func(context.Context, json.RawMessage) (string, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.declared.Finished {
				return "", errFinished
			}
			s.declared.Finished = true
			return "Finished.", nil
		},
	}
}

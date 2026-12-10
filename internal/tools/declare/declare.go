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
// nothing is silently lost: it is kept here, to be listed as a shortfall.
type Unsupported struct {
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
	logger *logging.Logger

	mu       sync.Mutex
	declared Declared
}

func New(reads *tools.Reads, logger *logging.Logger) *Toolset {
	return &Toolset{reads: reads, logger: logger}
}

func (s *Toolset) Declared() Declared {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Declared{
		Findings:    slices.Clone(s.declared.Findings),
		Unsupported: slices.Clone(s.declared.Unsupported),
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
			Description: "Record one finding. Every citation must be code you have read in this review, through the " +
				"material you were given or your read tools; a finding citing code you have not read is not recorded. " +
				"Cite lines on the side you read them: code read at the merge base is cited with at merge_base.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"severity":{"type":"string","enum":["blocking","advisory"]},` +
				`"anchor":{"type":"object","properties":{` +
				`"kind":{"type":"string","enum":["lines","file","change"]},` +
				`"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1}},` +
				`"required":["kind"],"additionalProperties":false},` +
				`"problem":{"type":"string","description":"What is wrong."},` +
				`"impact":{"type":"string","description":"Why it matters."},` +
				`"remedy":{"type":"string","description":"How to fix it."},` +
				`"proposal":{"type":"string","description":"Optionally, the concrete change that fixes it."},` +
				`"citations":{"type":"array","minItems":1,"items":{"type":"object","properties":{` +
				`"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1},` +
				`"at":{"type":"string","enum":["head","merge_base"],"description":"The side the lines are on; the head when left out."}},` +
				`"required":["path","start_line","end_line"],"additionalProperties":false}}},` +
				`"required":["severity","anchor","problem","impact","remedy","citations"],"additionalProperties":false}`),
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
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what record_finding takes: %w", err)
			}
			if err := validFinding(args.Severity, args.Anchor, args.Problem, args.Impact, args.Remedy, args.Citations); err != nil {
				return "", err
			}
			substance := review.Substance{Problem: args.Problem, Impact: args.Impact, Remedy: args.Remedy, Proposal: args.Proposal}

			s.mu.Lock()
			defer s.mu.Unlock()
			if s.declared.Finished {
				return "", errFinished
			}
			var unread []review.CodeRef
			for _, citation := range args.Citations {
				if !s.reads.Covers(citation) {
					unread = append(unread, citation)
				}
			}
			if len(unread) > 0 {
				s.declared.Unsupported = append(s.declared.Unsupported, Unsupported{
					Anchor: args.Anchor, Severity: args.Severity, Substance: substance, Unread: unread,
				})
				s.logger.WithContext(ctx).Info("finding refused: it cites code not read")
				return "", fmt.Errorf("not recorded: you have not read %s. Read them, then record the finding again", describe(unread))
			}

			id := review.FindingID(fmt.Sprintf("%s-%s-%d", partition, lens, len(s.declared.Findings)+1))
			for i := range args.Citations {
				args.Citations[i].Path = tools.CleanPath(args.Citations[i].Path)
				// A citation on the head leaves its side out, so each has one
				// spelling, and one written before sides existed still matches.
				if args.Citations[i].At == review.SideHead {
					args.Citations[i].At = ""
				}
			}
			if args.Anchor.Path != "" {
				args.Anchor.Path = tools.CleanPath(args.Anchor.Path)
			}
			s.declared.Findings = append(s.declared.Findings, review.Finding{
				ID: id, Lens: lens, Severity: args.Severity, Anchor: args.Anchor, Substance: substance, Citations: args.Citations,
			})
			return "Recorded as " + string(id) + ".", nil
		},
	}
}

func validFinding(severity review.Severity, anchor review.Anchor, problem, impact, remedy string, citations []review.CodeRef) error {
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
	if len(citations) == 0 {
		return errors.New("a finding needs at least one citation of the code it rests on")
	}
	for _, citation := range citations {
		if citation.Path == "" || citation.StartLine < 1 || citation.EndLine < citation.StartLine {
			return errors.New("each citation needs a path and a start_line no later than its end_line")
		}
		switch citation.At {
		case "", review.SideHead, review.SideMergeBase:
		default:
			return fmt.Errorf("a citation's at must be head or merge_base, not %q", citation.At)
		}
	}
	return nil
}

func describe(refs []review.CodeRef) string {
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		part := fmt.Sprintf("%s lines %d–%d", ref.Path, ref.StartLine, ref.EndLine)
		if ref.At == review.SideMergeBase {
			part += " at the merge base"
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

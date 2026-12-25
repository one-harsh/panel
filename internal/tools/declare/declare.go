package declare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// Room for what a refused claim usually left unread; more is for the read tools.
const (
	maxShownLines = 60
	maxShownBytes = 8 << 10
)

var errFinished = errors.New("you have already finished; nothing more can be declared")

// A claim resting on code its persona did not read is never a finding, and
// nothing is silently lost: it is listed as a shortfall while the code it
// cited stays unread and no standing finding carries it (DL-004, DL-005).
type Unsupported struct {
	ID string
	// A refused correction still replaces the finding it corrected once it
	// is recorded, so the two never stand side by side.
	Corrects  review.FindingID
	Anchor    review.Anchor
	Severity  review.Severity
	Substance review.Substance
	Unread    []review.CodeRef
}

type Declared struct {
	Findings    []review.Finding
	Retracted   []review.Retracted
	Unsupported []Unsupported
	Rechecked   map[review.FindingID]review.Recheck
	// By the withdrawn finding each is what remains of.
	Remains  map[review.FindingID]review.Finding
	Finished bool
}

// Nothing is silently lost: a declaration is never deleted, only given a
// status, so what stands is worked out from every declaration rather than
// kept by moving them.
type recorded struct {
	finding    review.Finding
	replacedBy review.FindingID
	retracted  string
}

type refused struct {
	claim Unsupported
	// Recorded again as this finding, which carries the claim while it, or
	// what replaced it, stands.
	recordedAs review.FindingID
	// Refused again as this claim, which carries the concern on: a claim
	// stays one claim, not two.
	refusedAgainAs string
}

type Toolset struct {
	reader repository.Reader
	trees  tools.Trees
	reads  *tools.Reads
	change review.Change
	// The review's own id, as hexadecimal digits.
	review string
	taken  map[string]bool
	logger *logging.Logger

	mu       sync.Mutex
	findings []recorded
	claims   []refused
	finished bool

	// Set for a re-check alone, which answers for these and raises nothing.
	earlier []Earlier
	answers map[review.FindingID]review.Recheck
	remains map[review.FindingID]review.Finding
	// What remains of a withdrawn finding, refused for citing unread code.
	unsupported map[review.FindingID]Unsupported
	// Finish has named the findings left unanswered, which it does once.
	reminded bool
}

func New(reader repository.Reader, trees tools.Trees, reads *tools.Reads, change review.Change, reviewID string, taken []review.FindingID, logger *logging.Logger) *Toolset {
	s := &Toolset{reader: reader, trees: trees, reads: reads, change: change, review: reviewID, taken: map[string]bool{}, logger: logger}
	for _, id := range taken {
		s.taken[string(id)] = true
	}
	return s
}

func (s *Toolset) Declared(ctx context.Context) Declared {
	s.mu.Lock()
	defer s.mu.Unlock()
	declared := Declared{Finished: s.finished, Rechecked: maps.Clone(s.answers), Remains: maps.Clone(s.remains)}
	for _, f := range s.findings {
		switch {
		case f.replacedBy != "":
			declared.Retracted = append(declared.Retracted, review.Retracted{Finding: f.finding, ReplacedBy: f.replacedBy})
		case f.retracted != "":
			declared.Retracted = append(declared.Retracted, review.Retracted{Finding: f.finding, Reason: f.retracted})
		default:
			declared.Findings = append(declared.Findings, f.finding)
		}
	}
	// A refused claim rests on unread code only while it stays unread: once
	// its persona reads what it cited, it has recorded the finding again or
	// dropped it on reading, and neither loses anything.
	read := 0
	for _, c := range s.claims {
		if !s.live(c) {
			continue
		}
		if slices.ContainsFunc(c.claim.Unread, func(ref review.CodeRef) bool { return !s.reads.Covers(ref) }) {
			declared.Unsupported = append(declared.Unsupported, c.claim)
			continue
		}
		read++
	}
	for _, earlier := range s.earlier {
		claim, refused := s.unsupported[earlier.Finding.ID]
		if refused && slices.ContainsFunc(claim.Unread, func(ref review.CodeRef) bool { return !s.reads.Covers(ref) }) {
			declared.Unsupported = append(declared.Unsupported, claim)
		}
	}
	if read > 0 {
		s.logger.WithContext(ctx).Info("refused claims no longer unsupported: their code was read after", logging.Claims(read))
	}
	return declared
}

func (s *Toolset) Finished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finished
}

const citationSchema = `{"type":"object","properties":{` +
	`"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1},` +
	`"at":{"type":"string","enum":["head","merge_base","base"],"description":"The side the lines are on; the head when left out."}},` +
	`"required":["path","start_line","end_line"],"additionalProperties":false}`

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
				`"severity":{"type":"string","enum":["blocking","advisory"],"description":"Your lens's own rating, had there been no guidance; never the guidance's."},` +
				`"guidance_severity":{"type":"string","enum":["blocking","advisory"],"description":"The guidance's rating of such a problem, where it gives one, whether or not it is yours. Panel settles a difference."},` +
				`"anchor":{"type":"object","properties":{` +
				`"kind":{"type":"string","enum":["lines","file","change"]},` +
				`"path":{"type":"string"},"start_line":{"type":"integer","minimum":1},"end_line":{"type":"integer","minimum":1}},` +
				`"required":["kind"],"additionalProperties":false},` +
				`"problem":{"type":"string","description":"What is wrong and where, in one sentence; the citations carry the code it rests on."},` +
				`"impact":{"type":"string","description":"Why it matters, in a sentence or two."},` +
				`"remedy":{"type":"string","description":"How to fix it, in a sentence or two."},` +
				`"proposal":{"type":"string","description":"Optionally, the concrete change that fixes it."},` +
				`"citations":{"type":"array","items":` + citationSchema + `},` +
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
			if len(s.earlier) > 0 {
				return "", errRaisesNothing
			}
			var args struct {
				Severity  review.Severity  `json:"severity"`          // severity of the finding according to the specialist's lens
				Guidance  review.Severity  `json:"guidance_severity"` // severity of the finding according to the guidance, e.g., REVIEW.md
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
			if args.Guidance != "" && args.Guidance != review.SeverityBlocking && args.Guidance != review.SeverityAdvisory {
				return "", fmt.Errorf("guidance_severity must be blocking or advisory, not %q", args.Guidance)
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
			if args.Guidance != "" && args.Guidance != args.Severity {
				s.logger.WithContext(ctx).Info("guidance asks for another severity than the lens gives: blocking is recorded", logging.Severity(args.Guidance))
				args.Severity = review.SeverityBlocking
			}
			substance := review.Substance{Problem: args.Problem, Impact: args.Impact, Remedy: args.Remedy, Proposal: args.Proposal}

			s.mu.Lock()
			defer s.mu.Unlock()
			if s.finished {
				return "", errFinished
			}
			replacedFinding, replacedClaim := -1, -1
			if args.Replaces != "" {
				var err error
				if replacedFinding, replacedClaim, err = s.nameable(args.Replaces); err != nil {
					return "", fmt.Errorf("not recorded: %w", err)
				}
			}
			if args.Anchor.Path != "" {
				args.Anchor.Path = tools.CleanPath(args.Anchor.Path)
			}
			var slips []string
			unread := s.unread(args.Citations)
			if len(unread) > 0 {
				unread, slips = s.existing(ctx, unread)
			}
			if len(unread) == 0 && len(slips) > 0 {
				s.logger.WithContext(ctx).Info("finding refused: it cites lines that do not exist", logging.Reason(strings.Join(slips, "; ")))
				return "", fmt.Errorf("not recorded: %s. Correct the citation, then record the finding again", strings.Join(slips, "; "))
			}
			if len(unread) > 0 {
				claim := Unsupported{
					ID: s.mint(fmt.Sprintf("%s-%s-refused-%d", partition, lens, len(s.claims)+1)), Anchor: args.Anchor, Severity: args.Severity,
					Substance: substance, Unread: unread,
				}
				switch {
				case replacedFinding >= 0:
					claim.Corrects = review.FindingID(args.Replaces)
				case replacedClaim >= 0:
					claim.Corrects = s.claims[replacedClaim].claim.Corrects
					s.claims[replacedClaim].refusedAgainAs = claim.ID
				}
				s.claims = append(s.claims, refused{claim: claim})
				s.logger.WithContext(ctx).Info("finding refused: it cites code not read", logging.Claim(claim.ID), logging.Unread(describe(unread)))
				var absent string
				if len(slips) > 0 {
					absent = ". Correct a citation too: " + strings.Join(slips, "; ")
				}
				if shown, ok := s.show(ctx, unread); ok {
					return "", fmt.Errorf("not recorded, and kept as the refused claim %s: you had not read the lines below, which it cites. If the "+
						"finding stands now that you have, record it again naming %s in replaces%s%s", claim.ID, claim.ID, absent, shown)
				}
				return "", fmt.Errorf("not recorded, and kept as the refused claim %s: you have not read %s. Read them, then record "+
					"the finding again naming %s in replaces%s", claim.ID, describe(unread), claim.ID, absent)
			}

			id := review.FindingID(s.mint(fmt.Sprintf("%s-%s-%d", partition, lens, len(s.findings)+1)))
			normalize(args.Citations)
			// TODO: an issue raised again after its earlier finding closed is
			// linked to it in recurs_of; until a lens can name that finding, it
			// is recorded unlinked.
			s.findings = append(s.findings, recorded{finding: review.Finding{
				ID: id, Lens: lens, Severity: args.Severity, Anchor: args.Anchor, Substance: substance,
				Citations: args.Citations, Quotes: args.Quotes, RaisedAt: s.change.Standing.Head,
			}})
			// Only what the persona names stops standing, never a declaration
			// that merely sits where the new one points.
			switch {
			case replacedFinding >= 0:
				s.replace(ctx, replacedFinding, id)
				return fmt.Sprintf("Recorded as %s, in place of %s.", id, args.Replaces), nil
			case replacedClaim >= 0:
				s.claims[replacedClaim].recordedAs = id
				s.logger.WithContext(ctx).Info("refused claim recorded again by its persona", logging.Claim(args.Replaces))
				if corrected := s.index(s.claims[replacedClaim].claim.Corrects); corrected >= 0 && s.standing(corrected) {
					s.replace(ctx, corrected, id)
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
			if s.finished {
				return "", errFinished
			}
			finding := s.index(args.ID)
			switch {
			// A refused claim is never retracted: dropped unread, it would be
			// a concern nobody checked (DL-005).
			case finding < 0 && s.claim(string(args.ID)) >= 0:
				if _, _, err := s.nameable(string(args.ID)); err != nil {
					return "", err
				}
				return "", fmt.Errorf("%s is a refused claim, which is never retracted: read the code it cited, or record the finding again naming it in replaces", args.ID)
			case finding < 0:
				return "", fmt.Errorf("none of your findings is recorded as %q", args.ID)
			case !s.standing(finding):
				return "", s.gone(finding)
			}
			s.findings[finding].retracted = args.Reason
			s.logger.WithContext(ctx).Info("finding retracted by its persona", logging.Finding(args.ID), logging.Reason(args.Reason))
			if counting := s.carriedBy(finding); counting > 0 {
				s.logger.WithContext(ctx).Info("refused claims count again: the finding carrying them was retracted", logging.Claims(counting))
			}
			return "Retracted " + string(args.ID) + ".", nil
		},
	}
}

func (s *Toolset) replace(ctx context.Context, finding int, by review.FindingID) {
	s.findings[finding].replacedBy = by
	replaced := s.findings[finding].finding
	s.logger.WithContext(ctx).Info("finding replaced by its persona", logging.Finding(replaced.ID), logging.Severity(replaced.Severity))
}

// What a persona may name in replaces: a finding that stands, or a refused
// claim that still counts. Anything else it once declared is answered with
// what became of it, so it is never left naming something it cannot reach.
func (s *Toolset) nameable(id string) (finding, claim int, err error) {
	if finding = s.index(review.FindingID(id)); finding >= 0 {
		if !s.standing(finding) {
			return -1, -1, s.gone(finding)
		}
		return finding, -1, nil
	}
	if claim = s.claim(id); claim >= 0 {
		c := s.claims[claim]
		switch {
		case c.refusedAgainAs != "":
			return -1, -1, fmt.Errorf("%s was refused again as %s; name that instead", id, c.refusedAgainAs)
		case s.carried(c):
			return -1, -1, fmt.Errorf("%s is carried by your finding %s; name that finding to correct it", id, s.findings[s.last(s.index(c.recordedAs))].finding.ID)
		}
		return -1, claim, nil
	}
	return -1, -1, fmt.Errorf("none of your findings or refused claims is %q", id)
}

func (s *Toolset) gone(finding int) error {
	f := s.findings[finding]
	if f.replacedBy != "" {
		return fmt.Errorf("%s was replaced by %s; name that instead", f.finding.ID, f.replacedBy)
	}
	return fmt.Errorf("%s is already retracted", f.finding.ID)
}

func (s *Toolset) index(id review.FindingID) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(s.findings, func(f recorded) bool { return f.finding.ID == id })
}

func (s *Toolset) claim(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(s.claims, func(c refused) bool { return c.claim.ID == id })
}

func (s *Toolset) standing(finding int) bool {
	return s.findings[finding].replacedBy == "" && s.findings[finding].retracted == ""
}

// Where a finding's replacements end: the one that stands, or the one
// retracted.
func (s *Toolset) last(finding int) int {
	for s.findings[finding].replacedBy != "" {
		finding = s.index(s.findings[finding].replacedBy)
	}
	return finding
}

func (s *Toolset) carried(c refused) bool {
	recordedAs := s.index(c.recordedAs)
	return recordedAs >= 0 && s.standing(s.last(recordedAs))
}

func (s *Toolset) live(c refused) bool {
	return c.refusedAgainAs == "" && !s.carried(c)
}

// Only a claim whose code is still unread counts again: one whose code was
// read since was recorded again on reading, or dropped, and loses nothing.
func (s *Toolset) carriedBy(finding int) int {
	counting := 0
	for _, c := range s.claims {
		recordedAs := s.index(c.recordedAs)
		if c.refusedAgainAs != "" || recordedAs < 0 || s.last(recordedAs) != finding {
			continue
		}
		if slices.ContainsFunc(c.claim.Unread, func(ref review.CodeRef) bool { return !s.reads.Covers(ref) }) {
			counting++
		}
	}
	return counting
}

// An id starts with its review's own, so no other review of the change, even of
// the same head, uses it for another finding. One that would meet a carried id
// takes more of the review's.
func (s *Toolset) mint(rest string) string {
	for n := shortReview; n < len(s.review); n++ {
		if id := s.review[:n] + "-" + rest; !s.taken[id] {
			return id
		}
	}
	return s.review + "-" + rest
}

const shortReview = 7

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
	return validCitations(citations)
}

func validCitations(citations []review.CodeRef) error {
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

// What there is to read of what was cited, and what there is not. Reading can
// never settle a line that does not exist, so it counts against no coverage: a
// citation of one is a slip, as a misquote is.
func (s *Toolset) existing(ctx context.Context, citations []review.CodeRef) (real []review.CodeRef, slips []string) {
	for _, citation := range citations {
		lines, err := s.lines(ctx, citation)
		var absent tools.Absent
		switch {
		case errors.As(err, &absent):
			slips = append(slips, absent.Error())
			continue
		case err != nil:
			// Nothing is silently lost: the claim is kept until its code can
			// be read.
			s.logger.WithContext(ctx).Warn("cited code could not be read to check it", logging.Error(err))
		case citation.EndLine > len(lines):
			slips = append(slips, fmt.Sprintf("%s has %d lines at %s, so there is no line %d", citation.Path, len(lines), tools.Where(citation.At), citation.EndLine))
			if citation.StartLine > len(lines) {
				continue
			}
			citation.EndLine = len(lines)
		}
		real = append(real, citation)
	}
	return real, slips
}

func (s *Toolset) lines(ctx context.Context, ref review.CodeRef) ([]string, error) {
	side, revision, err := s.trees.Resolve(ref.At)
	if err != nil {
		return nil, err
	}
	return tools.ReadLines(ctx, s.reader, revision, side, ref.Path)
}

// Citations may overlap, and each line is named once.
func (s *Toolset) unread(citations []review.CodeRef) []review.CodeRef {
	var unread []review.CodeRef
	named := tools.NewReads()
	for _, citation := range citations {
		for _, missing := range s.reads.Missing(citation) {
			unread = append(unread, named.Missing(missing)...)
			named.Mark(missing)
		}
	}
	return unread
}

// A few lines are shown in the refusal itself. It saves a turn spent reading
// them, and a persona whose budget is spent can no longer read.
func (s *Toolset) show(ctx context.Context, unread []review.CodeRef) (string, bool) {
	count := 0
	for _, ref := range unread {
		count += ref.EndLine - ref.StartLine + 1
	}
	if count > maxShownLines {
		return "", false
	}
	var b strings.Builder
	for _, ref := range unread {
		lines, err := s.lines(ctx, ref)
		if err != nil || ref.EndLine > len(lines) {
			return "", false
		}
		fmt.Fprintf(&b, "\n\n%s at %s, lines %d–%d of %d\n%s", ref.Path, tools.Where(ref.At), ref.StartLine, ref.EndLine, len(lines),
			tools.Numbered(ref.StartLine, lines[ref.StartLine-1:ref.EndLine]))
	}
	if b.Len() > maxShownBytes {
		return "", false
	}
	s.reads.Mark(unread...)
	return b.String(), true
}

func normalize(citations []review.CodeRef) {
	for i := range citations {
		citations[i].Path = tools.CleanPath(citations[i].Path)
		// A citation on the head leaves its side out, so each has one
		// spelling, and one written before sides existed still matches.
		if citations[i].At == review.SideHead {
			citations[i].At = ""
		}
	}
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
		Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.finished {
				return "", errFinished
			}
			left := s.unanswered()
			if len(left) > 0 && !s.reminded {
				s.reminded = true
				s.logger.WithContext(ctx).Info("finish refused once: earlier findings are left unanswered", logging.Problems(len(left)))
				return "", fmt.Errorf("not finished: no answer for %s. A finding without one stays open, and a blocking one keeps the change blocked. "+
					"If any is fixed, answer for it now with recheck_finding; if none is, call finish again", named(left))
			}
			// Nothing is silently lost: it stays open. No answer is recorded for
			// it, since "holds" would say its lens found the issue at this head.
			for _, finding := range left {
				s.logger.WithContext(ctx).Info("earlier finding stays open: its re-check finished without an answer for it", logging.Finding(finding.ID))
			}
			s.finished = true
			return "Finished.", nil
		},
	}
}

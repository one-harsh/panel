package rules

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/one-harsh/panel/internal/review"
)

const File = ".panel.yaml"

const version = 1

const maxReasonBytes = 200

const (
	operatorLayer   = "the operator's rules"
	repositoryLayer = "the repository's rules"
)

var builtIn = []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests}

type NeverSkip struct {
	Paths  []string      `yaml:"paths"`
	Lenses []review.Lens `yaml:"lenses"`
}

type Exclude struct {
	Paths  []string `yaml:"paths"`
	Reason string   `yaml:"reason"`
	layer  string
}

type Risk struct {
	Paths  []string `yaml:"paths"`
	Reason string   `yaml:"reason"`
	layer  string
}

// A repository's rules share the operator's schema, less what only the
// operator decides, so a field only the operator may set is refused here as
// unknown rather than read and ignored.
type Repository struct {
	Version   schemaVersion    `yaml:"version"`
	Lenses    RepositoryLenses `yaml:"lenses"`
	NeverSkip []NeverSkip      `yaml:"never_skip"`
	Exclude   []Exclude        `yaml:"exclude"`
	Risk      []Risk           `yaml:"risk"`
	// Asks that count only where the operator lets the repository decide.
	Acting         Acting `yaml:"acting"`
	RequestChanges *bool  `yaml:"request_changes"`
}

type schemaVersion int

// Decoded as a plain int, a fractional version such as 1.2 is truncated to 1
// and read as a schema it was never written for.
func (v *schemaVersion) UnmarshalYAML(node *yaml.Node) error {
	if node.ShortTag() != "!!int" {
		return fmt.Errorf("version is %q, not a whole number; this Panel reads version: %d", shortened(node.Value), version)
	}
	var whole int
	if err := node.Decode(&whole); err != nil {
		return err
	}
	*v = schemaVersion(whole)
	return nil
}

type RepositoryLenses struct {
	Off []review.Lens `yaml:"off"`
}

type Operator struct {
	Lenses         OperatorLenses `yaml:"lenses"`
	NeverSkip      []NeverSkip    `yaml:"never_skip"`
	Exclude        []Exclude      `yaml:"exclude"`
	Risk           []Risk         `yaml:"risk"`
	Guidance       string         `yaml:"guidance"`
	RequestChanges RequestChanges `yaml:"request_changes"`
}

type OperatorLenses struct {
	Off      []review.Lens `yaml:"off"`
	Released []review.Lens `yaml:"released"`
}

type Rules struct {
	Lenses     []review.Lens
	NeverSkip  []NeverSkip
	Exclude    []Exclude
	Risk       []Risk
	NotApplied []review.RuleNotApplied
}

// Parse refuses anything it cannot read exactly as written: rules that cannot
// be read fail the review rather than letting it run as though there were
// none, and a field misspelt would otherwise loosen the review in silence.
func Parse(data []byte) (Repository, error) {
	var parsed Repository
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&parsed); err != nil {
		if errors.Is(err, io.EOF) {
			return Repository{}, fmt.Errorf("the file holds no rules; it needs at least version: %d", version)
		}
		// The parser names the types it decodes into, which mean nothing to
		// whoever wrote the file, and the error reaches a review's risks.
		if typed := (*yaml.TypeError)(nil); errors.As(err, &typed) {
			problems := make([]string, 0, shownProblems+1)
			for _, problem := range typed.Errors[:min(len(typed.Errors), shownProblems)] {
				problems = append(problems, inFilesTerms(problem))
			}
			if more := len(typed.Errors) - shownProblems; more > 0 {
				problems = append(problems, fmt.Sprintf("and %d more", more))
			}
			// A file cannot make a review's risks say more about it than any
			// other reason it gives.
			return Repository{}, errors.New(capped(strings.Join(problems, "; ")))
		}
		return Repository{}, err
	}
	if err := decoder.Decode(&Repository{}); !errors.Is(err, io.EOF) {
		return Repository{}, errors.New("the file holds more than one document")
	}
	switch parsed.Version {
	case version:
	case 0:
		return Repository{}, fmt.Errorf("version is required; this Panel reads version %d", version)
	default:
		return Repository{}, fmt.Errorf("version %d is not one this Panel reads; it reads version %d", parsed.Version, version)
	}
	if err := checkLenses("lenses.off", parsed.Lenses.Off); err != nil {
		return Repository{}, err
	}
	if err := checkNeverSkip(parsed.NeverSkip, parsed.Lenses.Off); err != nil {
		return Repository{}, err
	}
	if err := checkExclude(parsed.Exclude); err != nil {
		return Repository{}, err
	}
	if err := checkRisk(parsed.Risk); err != nil {
		return Repository{}, err
	}
	if err := checkActing("acting", parsed.Acting, ActingOn, ActingOff); err != nil {
		return Repository{}, err
	}
	return parsed, nil
}

func (o Operator) Check() error {
	if err := checkLenses("lenses.off", o.Lenses.Off); err != nil {
		return err
	}
	if err := checkLenses("lenses.released", o.Lenses.Released); err != nil {
		return err
	}
	if len(remaining(o.Lenses.Off)) == 0 {
		return errors.New("lenses.off turns off every lens, leaving nothing to examine a change")
	}
	if err := checkNeverSkip(o.NeverSkip, o.Lenses.Off); err != nil {
		return err
	}
	if err := checkExclude(o.Exclude); err != nil {
		return err
	}
	return checkRisk(o.Risk)
}

func checkExclude(entries []Exclude) error {
	for i, entry := range entries {
		if err := checkPathRule(fmt.Sprintf("exclude[%d]", i), entry.Paths, entry.Reason); err != nil {
			return err
		}
	}
	return nil
}

func checkRisk(entries []Risk) error {
	for i, entry := range entries {
		if err := checkPathRule(fmt.Sprintf("risk[%d]", i), entry.Paths, entry.Reason); err != nil {
			return err
		}
	}
	return nil
}

func checkPathRule(field string, paths []string, reason string) error {
	if len(paths) == 0 {
		return fmt.Errorf("%s names no paths", field)
	}
	for _, pattern := range paths {
		if err := checkPattern(pattern); err != nil {
			return fmt.Errorf("%s.paths: %q %w", field, pattern, err)
		}
	}
	if strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s.reason is one line, with no control characters", field)
	}
	return nil
}

func checkLenses(field string, lenses []review.Lens) error {
	for _, lens := range lenses {
		if !slices.Contains(builtIn, lens) {
			return fmt.Errorf("%s names %q, which is not a lens; the lenses are %s", field, lens, joined(builtIn))
		}
	}
	return nil
}

func checkNeverSkip(entries []NeverSkip, off []review.Lens) error {
	for i, entry := range entries {
		field := fmt.Sprintf("never_skip[%d]", i)
		if len(entry.Paths) == 0 {
			return fmt.Errorf("%s names no paths", field)
		}
		if len(entry.Lenses) == 0 {
			return fmt.Errorf("%s names no lenses", field)
		}
		if err := checkLenses(field+".lenses", entry.Lenses); err != nil {
			return err
		}
		for _, lens := range entry.Lenses {
			if slices.Contains(off, lens) {
				return fmt.Errorf("%s names %s, which lenses.off turns off", field, lens)
			}
		}
		for _, pattern := range entry.Paths {
			if err := checkPattern(pattern); err != nil {
				return fmt.Errorf("%s.paths: %q %w", field, pattern, err)
			}
		}
	}
	return nil
}

// Merge never lets a repository loosen what the operator made mandatory. What
// it asked for and did not get is kept with Panel's reason, so the
// repository's owner learns of it from the review rather than not at all.
func Merge(operator Operator, repository Repository) Rules {
	var notApplied []review.RuleNotApplied
	// An ask written twice is still one ask, so the review says it once.
	refuse := func(rule, reason string) {
		refusal := review.RuleNotApplied{File: File, Rule: rule, Reason: reason}
		if !slices.Contains(notApplied, refusal) {
			notApplied = append(notApplied, refusal)
		}
	}

	off := slices.Clone(operator.Lenses.Off)
	var turnedOff []review.Lens
	for _, lens := range repository.Lenses.Off {
		rule := "lenses.off: " + string(lens)
		switch {
		case slices.Contains(off, lens) || slices.Contains(turnedOff, lens):
		case !slices.Contains(operator.Lenses.Released, lens):
			refuse(rule, fmt.Sprintf("the operator has not released the %s lens, so it examines every change", lens))
		case len(patternsFor(operator.NeverSkip, lens)) > 0:
			refuse(rule, fmt.Sprintf("the operator's rules never skip %s on %s", lens, strings.Join(patternsFor(operator.NeverSkip, lens), ", ")))
		default:
			turnedOff = append(turnedOff, lens)
		}
	}
	if len(remaining(append(slices.Clone(off), turnedOff...))) == 0 {
		for _, lens := range turnedOff {
			refuse("lenses.off: "+string(lens), "it would leave no lens to examine the change")
		}
		turnedOff = nil
	}
	off = append(off, turnedOff...)

	neverSkip := slices.Clone(operator.NeverSkip)
	for _, entry := range repository.NeverSkip {
		var kept []review.Lens
		for _, lens := range entry.Lenses {
			if slices.Contains(off, lens) {
				refuse(fmt.Sprintf("never_skip: %s on %s", lens, strings.Join(entry.Paths, ", ")),
					fmt.Sprintf("the operator's rules turn the %s lens off", lens))
				continue
			}
			kept = append(kept, lens)
		}
		if len(kept) > 0 {
			neverSkip = append(neverSkip, NeverSkip{Paths: slices.Clone(entry.Paths), Lenses: kept})
		}
	}
	var exclude []Exclude
	for _, entry := range operator.Exclude {
		entry.layer = operatorLayer
		exclude = append(exclude, entry)
	}
	for _, entry := range repository.Exclude {
		entry.layer = repositoryLayer
		exclude = append(exclude, entry)
	}
	var risk []Risk
	for _, entry := range operator.Risk {
		entry.layer = operatorLayer
		risk = append(risk, entry)
	}
	for _, entry := range repository.Risk {
		entry.layer = repositoryLayer
		risk = append(risk, entry)
	}
	return Rules{Lenses: remaining(off), NeverSkip: neverSkip, Exclude: exclude, Risk: risk, NotApplied: notApplied}
}

func (r Rules) Risks(path string) []string {
	var reasons []string
	for _, entry := range r.Risk {
		for _, pattern := range entry.Paths {
			if !match(pattern, path) {
				continue
			}
			reason := fmt.Sprintf("%s name %s as needing a person", entry.layer, Quote(capped(pattern)))
			if entry.Reason != "" {
				reason += ": " + Quote(capped(entry.Reason))
			}
			reasons = append(reasons, reason)
			break
		}
	}
	return reasons
}

func (r Rules) Excludes(hunk review.Hunk) (reason string, refused *review.RuleNotApplied, excluded bool) {
	entry, pattern, ok := r.exclusionOf(hunk.Path)
	if !ok {
		return "", nil, false
	}
	// Moving code into or out of an excluded path must not hide it.
	if hunk.OldPath != "" {
		if _, _, ok := r.exclusionOf(hunk.OldPath); !ok {
			return "", nil, false
		}
	}
	// A repository never loosens a mandatory rule.
	for _, path := range []string{hunk.Path, hunk.OldPath} {
		for _, lens := range r.Lenses {
			if path == "" {
				continue
			}
			if covering, forbidden := r.ForbidsSkip(lens, path); forbidden {
				if asked, ok := r.repositoryExclusionOf(hunk); ok {
					refused = &review.RuleNotApplied{File: File, Rule: "exclude: " + asked,
						Reason: fmt.Sprintf("the rules never skip %s on %s", lens, Quote(covering))}
				}
				return "", refused, false
			}
		}
	}
	reason = fmt.Sprintf("excluded by %s (%s)", entry.layer, Quote(pattern))
	if entry.Reason != "" {
		reason += ": " + Quote(capped(entry.Reason))
	}
	return reason, nil, true
}

// A reason reaches the Scout's opening for every file it excludes, so a rule
// cannot spend a review's tokens through it.
func capped(reason string) string {
	if len(reason) <= maxReasonBytes {
		return reason
	}
	cut := maxReasonBytes
	for cut > 0 && !utf8.RuneStart(reason[cut]) {
		cut--
	}
	return reason[:cut] + "…"
}

// The repository's own ask, though an operator's exclusion matched first.
func (r Rules) repositoryExclusionOf(hunk review.Hunk) (string, bool) {
	for _, path := range []string{hunk.Path, hunk.OldPath} {
		for _, entry := range r.Exclude {
			for _, pattern := range entry.Paths {
				if path != "" && entry.layer == repositoryLayer && match(pattern, path) {
					return pattern, true
				}
			}
		}
	}
	return "", false
}

func (r Rules) exclusionOf(path string) (Exclude, string, bool) {
	for _, entry := range r.Exclude {
		for _, pattern := range entry.Paths {
			if match(pattern, path) {
				return entry, pattern, true
			}
		}
	}
	return Exclude{}, "", false
}

func (r Rules) ForbidsSkip(lens review.Lens, path string) (string, bool) {
	for _, entry := range r.NeverSkip {
		if !slices.Contains(entry.Lenses, lens) {
			continue
		}
		for _, pattern := range entry.Paths {
			if match(pattern, path) {
				return pattern, true
			}
		}
	}
	return "", false
}

func (r Rules) Default() bool {
	return slices.Equal(r.Lenses, builtIn) && len(r.NeverSkip) == 0
}

func (r Rules) Off() []review.Lens {
	var off []review.Lens
	for _, lens := range builtIn {
		if !slices.Contains(r.Lenses, lens) {
			off = append(off, lens)
		}
	}
	return off
}

func remaining(off []review.Lens) []review.Lens {
	var on []review.Lens
	for _, lens := range builtIn {
		if !slices.Contains(off, lens) {
			on = append(on, lens)
		}
	}
	return on
}

func patternsFor(entries []NeverSkip, lens review.Lens) []string {
	var patterns []string
	for _, entry := range entries {
		if slices.Contains(entry.Lenses, lens) {
			patterns = append(patterns, entry.Paths...)
		}
	}
	return patterns
}

func joined(lenses []review.Lens) string {
	names := make([]string, len(lenses))
	for i, lens := range lenses {
		names[i] = string(lens)
	}
	return strings.Join(names, ", ")
}

var (
	located = regexp.MustCompile(`^(line [0-9]+): `)
	kinds   = map[string]string{"str": "text", "map": "a mapping", "seq": "a list", "int": "a number", "float": "a number", "bool": "true or false", "null": "nothing"}
)

// shownProblems bounds what a file can make a review's risks say about it.
const shownProblems = 3

// Each problem is rebuilt from its parts rather than trimmed: the parser's
// message ends in the type it decodes into, and a field or value the file
// wrote can hold any text, the parser's own words included. What the field
// takes is never guessed from a type's name.
func inFilesTerms(problem string) string {
	line := located.FindStringSubmatch(problem)
	if line == nil {
		return "a value cannot be read as written"
	}
	rest := strings.TrimPrefix(problem, line[0])
	if field, ok := strings.CutPrefix(rest, "field "); ok {
		if at := strings.LastIndex(field, " not found in type "); at >= 0 {
			return fmt.Sprintf("%s: field %s not found", line[1], Quote(shortened(field[:at])))
		}
	}
	if key, ok := strings.CutPrefix(rest, "mapping key "); ok {
		if at := strings.LastIndex(key, " already defined at "); at >= 0 {
			if first := located.FindStringSubmatch(key[at+len(" already defined at "):] + ": "); first != nil {
				return fmt.Sprintf("%s: %s is written twice, first at %s", line[1], Quote(shortened(strings.Trim(key[:at], `"`))), first[1])
			}
		}
	}
	if value, ok := strings.CutPrefix(rest, "cannot unmarshal !!"); ok {
		if at := strings.LastIndex(value, " into "); at >= 0 {
			tag, written, _ := strings.Cut(value[:at], " ")
			found, known := kinds[tag]
			if !known {
				found = "a value"
			}
			if written != "" {
				found += " " + Quote(shortened(strings.Trim(written, "`")))
			}
			return fmt.Sprintf("%s: found %s, which this field does not take", line[1], found)
		}
	}
	return line[1] + ": a value cannot be read as written"
}

func shortened(text string) string {
	if runes := []rune(text); len(runes) > 60 {
		return string(runes[:60]) + "…"
	}
	return text
}

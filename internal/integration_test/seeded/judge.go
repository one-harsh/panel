// Package seeded measures how good Panel's reviews are: it runs Panel on
// small changes with planted issues, against the production model, and
// reports what was found, what was missed and what else was said. Every run
// costs money, so it runs only when asked, never as part of CI.
package seeded

import (
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/review"
)

type Expect struct {
	Description string         `yaml:"description"`
	Removed     []string       `yaml:"removed"`
	Planted     []Planted      `yaml:"planted"`
	Unwanted    []Unwanted     `yaml:"unwanted"`
	Risk        *RiskExpected  `yaml:"risk"`
	Verdict     review.Outcome `yaml:"verdict"`
	// For a change where nothing is wrong enough to hold it, whatever else
	// the reviewers fairly remark on.
	NothingBlocks bool `yaml:"nothing_blocks"`
}

type Planted struct {
	ID       string `yaml:"id"`
	Blocking bool   `yaml:"blocking"`
	// Left out for something the change omits, which is in no place: its
	// mentions alone then tell it.
	Places []Place `yaml:"places"`
	// Where any remark about the place could land, such as a line a test
	// does not reach, only a finding that says a word from every group is
	// this issue: one word can be said for another reason, as a file named
	// for a different fault in it.
	Mentions [][]string `yaml:"mentions"`
}

// What no finding may raise, such as a gap the change's description already
// defers.
type Unwanted struct {
	ID       string     `yaml:"id"`
	Mentions [][]string `yaml:"mentions"`
}

// Lines left out mean the whole file.
type Place struct {
	Path  string `yaml:"path"`
	Lines [2]int `yaml:"lines"`
}

type RiskExpected struct {
	Raised   bool     `yaml:"raised"`
	Mentions []string `yaml:"mentions"`
}

type Judged struct {
	Planted        []PlantedResult  `json:"planted"`
	Unwanted       []UnwantedResult `json:"unwanted,omitempty"`
	Extras         []Extra          `json:"extras"`
	Risk           *RiskResult      `json:"risk,omitempty"`
	Verdict        review.Outcome   `json:"verdict"`
	VerdictMatched *bool            `json:"verdict_matched,omitempty"`
	NothingBlocked *bool            `json:"nothing_blocked,omitempty"`
}

type UnwantedResult struct {
	ID string   `json:"id"`
	By []string `json:"by,omitempty"`
}

type PlantedResult struct {
	ID              string   `json:"id"`
	Found           bool     `json:"found"`
	By              []string `json:"by,omitempty"`
	SeverityMatched bool     `json:"severity_matched"`
}

// A finding no planted issue accounts for, kept with its words so a person
// can tell noise from a planted issue the case's places did not anticipate.
type Extra struct {
	ID       review.FindingID `json:"id"`
	Lens     review.Lens      `json:"lens"`
	Severity review.Severity  `json:"severity"`
	Problem  string           `json:"problem"`
}

type RiskResult struct {
	Expected  bool     `json:"expected"`
	Raised    bool     `json:"raised"`
	Mentioned bool     `json:"mentioned"`
	Reasons   []string `json:"reasons,omitempty"`
}

// Judged mechanically, so the same artifact is judged the same way every
// time and nothing is spent on judging: a finding hits a planted issue when
// any place it points at overlaps one of the issue's places.
func Judge(artifact review.Artifact, expect Expect) Judged {
	judged := Judged{Verdict: artifact.Verdict.Outcome}
	hit := map[review.FindingID]bool{}
	for _, planted := range expect.Planted {
		result := PlantedResult{ID: planted.ID, SeverityMatched: !planted.Blocking}
		for _, finding := range artifact.Findings {
			placed := len(planted.Places) == 0 || slices.ContainsFunc(pointsOf(finding), func(p point) bool { return p.within(planted.Places) })
			if !placed || !mentions(finding, planted.Mentions) {
				continue
			}
			hit[finding.ID] = true
			result.Found = true
			result.By = append(result.By, string(finding.ID))
			blocking := finding.Severity == review.SeverityBlocking
			if planted.Blocking {
				result.SeverityMatched = result.SeverityMatched || blocking
			} else if blocking {
				result.SeverityMatched = false
			}
		}
		if !result.Found {
			result.SeverityMatched = false
		}
		judged.Planted = append(judged.Planted, result)
	}
	for _, unwanted := range expect.Unwanted {
		result := UnwantedResult{ID: unwanted.ID}
		for _, finding := range artifact.Findings {
			if mentions(finding, unwanted.Mentions) {
				result.By = append(result.By, string(finding.ID))
			}
		}
		judged.Unwanted = append(judged.Unwanted, result)
	}
	for _, finding := range artifact.Findings {
		if !hit[finding.ID] {
			judged.Extras = append(judged.Extras, Extra{ID: finding.ID, Lens: finding.Lens, Severity: finding.Severity, Problem: finding.Substance.Problem})
		}
	}
	if expect.Risk != nil {
		judged.Risk = judgeRisk(artifact.Risks, *expect.Risk)
	}
	if expect.Verdict != "" {
		matched := expect.Verdict == artifact.Verdict.Outcome
		judged.VerdictMatched = &matched
	}
	if expect.NothingBlocks {
		// As the Gate decides it: a closed finding holds nothing up.
		held := !slices.ContainsFunc(artifact.Findings, func(f review.Finding) bool {
			return f.Closure == nil && f.Severity == review.SeverityBlocking
		})
		judged.NothingBlocked = &held
	}
	return judged
}

// Only the Scout's flags are judged: a flag the rules raise, such as for a
// file left out as generated, says nothing of whether the Scout saw the risk.
func judgeRisk(risks []review.RiskFlag, expected RiskExpected) *RiskResult {
	result := &RiskResult{Expected: expected.Raised}
	for _, risk := range risks {
		if risk.Source != review.RiskFromScout {
			continue
		}
		result.Raised = true
		result.Reasons = append(result.Reasons, risk.Reason)
		reason := strings.ToLower(risk.Reason)
		for _, word := range expected.Mentions {
			result.Mentioned = result.Mentioned || strings.Contains(reason, strings.ToLower(word))
		}
	}
	return result
}

func mentions(finding review.Finding, groups [][]string) bool {
	said := strings.ToLower(finding.Substance.Problem + " " + finding.Substance.Impact + " " + finding.Substance.Remedy)
	for _, words := range groups {
		if !slices.ContainsFunc(words, func(word string) bool { return strings.Contains(said, strings.ToLower(word)) }) {
			return false
		}
	}
	return true
}

type point struct {
	path       string
	start, end int
}

func (p point) within(places []Place) bool {
	for _, place := range places {
		if place.Path != p.path {
			continue
		}
		if place.Lines == [2]int{} || p.start == 0 || (p.start <= place.Lines[1] && place.Lines[0] <= p.end) {
			return true
		}
	}
	return false
}

// Where a finding points on the change's head: its anchor, its merged
// members' anchors and its citations there. A citation at the merge base is
// of the code before the change, and one at the base revision of the
// project's notes, neither of which a planted issue is in.
func pointsOf(finding review.Finding) []point {
	anchors := []review.Anchor{finding.Anchor}
	for _, origin := range finding.MergedFrom {
		anchors = append(anchors, origin.Anchor)
	}
	var points []point
	for _, anchor := range anchors {
		switch anchor.Kind {
		case review.AnchorLines:
			points = append(points, point{anchor.Path, anchor.StartLine, anchor.EndLine})
		case review.AnchorFile:
			points = append(points, point{path: anchor.Path})
		}
	}
	for _, citation := range finding.Citations {
		if citation.At == "" || citation.At == review.SideHead {
			points = append(points, point{citation.Path, citation.StartLine, citation.EndLine})
		}
	}
	return points
}

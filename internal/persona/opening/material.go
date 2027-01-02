package opening

import (
	"regexp"
	"strconv"
	"strings"
)

type kind string

const (
	kindNotes           kind = "project_notes"
	kindNotesNotShown   kind = "project_notes_not_shown"
	kindListing         kind = "root_listing"
	kindReadme          kind = "readme"
	kindExcluded        kind = "excluded"
	kindMarked          kind = "marked_as_generated"
	kindDescription     kind = "description"
	kindIssue           kind = "issue"
	kindIssuesNotShown  kind = "issues_not_shown"
	kindPlan            kind = "plan"
	kindSince           kind = "since_earlier_review"
	kindDiff            kind = "diff"
	kindMap             kind = "map"
	kindOrientation     kind = "orientation"
	kindAssessment      kind = "assessment"
	kindFinding         kind = "finding"
	kindEarlierFinding  kind = "earlier_finding"
	kindReported        kind = "reported_problem"
	kindClosedFinding   kind = "closed_finding"
	kindReply           kind = "reply"
	kindComment         kind = "comment"
	kindRisk            kind = "risk"
	kindRiskLines       kind = "risk_lines"
	kindLastReview      kind = "last_review"
	kindQuestion        kind = "question"
	kindEarlierQuestion kind = "earlier_question"
	kindEarlierAnswer   kind = "earlier_answer"
)

const (
	tag         = "material"
	guidanceTag = "guidance"
)

// A model may read any of these as a closing tag, so all of them count: any
// case, spaces around the slash, and anything trailing the name.
var closing = map[string]*regexp.Regexp{tag: closingOf(tag), guidanceTag: closingOf(guidanceTag)}

func closingOf(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)<\s*/\s*(` + name + `(?:-[0-9]+)?)`)
}

// The body is never escaped: escaping would hide the escaping bugs the security
// lens looks for, and would change the code a persona reads and quotes. A tag
// whose name the body never closes keeps it in its place just as well.
func wrap(of kind, body string) string {
	return element(tag, ` kind="`+string(of)+`"`, body)
}

func element(plain, attributes, body string) string {
	name := nameFor(plain, body)
	return "<" + name + attributes + ">" + "\n" + body + "\n</" + name + ">"
}

// The plain name unless the body closes it, so the name depends on the body
// alone and two personas given the same body are given the same bytes.
func nameFor(plain, body string) string {
	closed := map[string]bool{}
	for _, match := range closing[plain].FindAllStringSubmatch(body, -1) {
		closed[strings.ToLower(match[1])] = true
	}
	name := plain
	for number := 2; closed[name]; number++ {
		name = plain + "-" + strconv.Itoa(number)
	}
	return name
}

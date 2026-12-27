package layout

import (
	"net/url"
	"regexp"
)

// Escaped as a query, an id holds no character that could end the comment
// that hides it.
func ThreadMarker(finding string) string {
	return "<!-- panel:finding:" + url.QueryEscape(finding) + " -->"
}

func RiskMarker(risk string) string {
	return "<!-- panel:risk:" + url.QueryEscape(risk) + " -->"
}

// Only at the end of a comment, since a proposal above it can quote one.
var threadMarker = regexp.MustCompile(`<!-- panel:(finding|risk):(\S+) -->\s*$`)

func FindingOf(body string) (string, bool) { return heldBy(body, "finding") }

func RiskOf(body string) (string, bool) { return heldBy(body, "risk") }

func heldBy(body, kind string) (string, bool) {
	held := threadMarker.FindStringSubmatch(body)
	if held == nil || held[1] != kind {
		return "", false
	}
	id, err := url.QueryUnescape(held[2])
	return id, err == nil
}

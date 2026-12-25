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

// Only at the end of a comment, since a proposal above it can quote one.
var threadMarker = regexp.MustCompile(`<!-- panel:finding:(\S+) -->\s*$`)

func FindingOf(body string) (string, bool) {
	held := threadMarker.FindStringSubmatch(body)
	if held == nil {
		return "", false
	}
	finding, err := url.QueryUnescape(held[1])
	return finding, err == nil
}

package layout

import (
	"net/url"
	"regexp"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Escaped as a query, an id holds no character that could end the comment
// that hides it.
func ThreadMarker(finding string) string {
	return "<!-- panel:finding:" + url.QueryEscape(finding) + " -->"
}

// Names the head, so a retry does not tell the same move twice.
func MovedMarker(head surfacev1.Revision) string {
	return "<!-- panel:moved:" + url.QueryEscape(string(head)) + " -->"
}

func TellsMove(body string) bool { return strings.Contains(body, "<!-- panel:moved:") }

// In Panel's reply on a thread whose comment someone else edited.
const ContinuedMarker = "<!-- panel:continued -->"

func RiskMarker(risk string) string {
	return "<!-- panel:risk:" + url.QueryEscape(risk) + " -->"
}

// In Panel's answer to a reply on a risk: the name of the reply it answers.
func AnsweredMarker(to string) string {
	return "<!-- panel:answered:" + url.QueryEscape(to) + " -->"
}

var answeredMarker = regexp.MustCompile(`<!-- panel:answered:(\S+) -->`)

// The names Panel's own replies on a thread hold, oldest first.
func Answered(replies []string) []string {
	var answered []string
	for _, reply := range replies {
		if held := answeredMarker.FindStringSubmatch(reply); held != nil {
			if to, err := url.QueryUnescape(held[1]); err == nil {
				answered = append(answered, to)
			}
		}
	}
	return answered
}

// Only at the end of a comment, since a proposal above it can quote one.
var threadMarker = regexp.MustCompile(`<!-- panel:(finding|risk):(\S+) -->\s*$`)

func FindingOf(body string) (string, bool) { return heldBy(body, "finding") }

func RiskOf(body string) (string, bool) { return heldBy(body, "risk") }

// The finding or risk a comment of Panel's is about.
func HeldIn(body string) (string, bool) {
	if id, held := FindingOf(body); held {
		return id, true
	}
	return RiskOf(body)
}

func heldBy(body, kind string) (string, bool) {
	held := threadMarker.FindStringSubmatch(body)
	if held == nil || held[1] != kind {
		return "", false
	}
	id, err := url.QueryUnescape(held[2])
	return id, err == nil
}

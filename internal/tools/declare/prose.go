package declare

import (
	"fmt"
	"strings"
)

// Each limit sits a little above the shape it is named for, which is what the
// charters ask for, so a persona writing to the shape is never refused. The
// numbers appear only in a refusal, so no persona writes up to them, and text
// over a limit is refused rather than cut, since cutting would change what
// was said.
const (
	oneSentenceWords    = 35
	sentenceOrTwoWords  = 60
	fewSentencesWords   = 100
	shortParagraphWords = 150
	// Only a sanity cap: on prose no person reads, a refusal costs a whole
	// rewrite to save a few cheap input tokens.
	forPersonasWords = 300
)

// A limit protects its reader's attention, so who reads a field sets it:
// prose a surface shows people keeps the shape's limit, and prose only other
// personas read gets the sanity cap. A field a surface starts showing moves
// to its reader's limit here.
const (
	intentWords = forPersonasWords
	// Every Specialist's opening carries it, so its length is paid in every
	// one, not only in a reader's attention.
	productWords     = fewSentencesWords
	connectionsWords = forPersonasWords
	questionWords    = forPersonasWords
	skipReasonWords  = forPersonasWords
	riskReasonWords  = oneSentenceWords
	widenWords       = oneSentenceWords
	findingWords     = sentenceOrTwoWords
	summaryWords     = shortParagraphWords
)

type prose struct {
	field string
	text  string
	most  int
}

// Words are runs of characters between spaces, which fits the English the
// charters are written in and personas write.
func overLimits(of ...prose) []string {
	var over []string
	for _, p := range of {
		if words := len(strings.Fields(p.text)); words > p.most {
			over = append(over, fmt.Sprintf("%s has %d words, and the most is %d", p.field, words, p.most))
		}
	}
	return over
}

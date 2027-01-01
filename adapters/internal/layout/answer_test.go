package layout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var askedOf = surfacev1.Change{Repository: "acme/shop", Head: "9f2c1d7e", Target: "main", MergeBase: "41ab2c9d"}

func onAHost(profile Profile) Profile {
	return profile.On(Host{Reviewed: askedOf.Head, LinkTo: func(anchor surfacev1.Anchor, at surfacev1.Revision) string {
		return "https://host.test/" + string(at) + "/" + *anchor.Path
	}})
}

func TestMessageAnswer_QuotesTheQuestionAndLinksTheCodeItRestsOn(t *testing.T) {
	text, next := "It carries a key.\n\nSo `retry` is safe.", surfacev1.AnswerNextAskForReview
	mergeBase, base := surfacev1.CodeRefAtMergeBase, surfacev1.CodeRefAtBase
	answer := surfacev1.MessageAnswer{Text: &text, Next: &next, Citations: []surfacev1.CodeRef{
		{Path: "pay.go", StartLine: 40, EndLine: 52},
		{Path: "old.go", StartLine: 7, EndLine: 7, At: &mergeBase},
		{Path: "NOTES", StartLine: 1, EndLine: 2, At: &base},
	}}

	assert.Equal(t, "> why is it safe?\n\nIt carries a key\\.\n\nSo `retry` is safe\\.\n\n"+
		"**Code:** [`pay.go:40–52`](https://host.test/9f2c1d7e/pay.go), [`old.go:7`](https://host.test/41ab2c9d/old.go) as of `41ab2c9`, `NOTES:1–2` on `main`\n\n"+
		"**This may change the verdict.** To review again, ask for it.\n\n*Read at `9f2c1d7`.*",
		MessageAnswer(answer, "why is it safe?", askedOf, "ask for it", onAHost(CommonMark)))
}

func TestMessageAnswer_WhereAThreadHoldsTheQuestionItIsNotQuotedAndNothingElseIsSaid(t *testing.T) {
	text := "Yes"

	assert.Equal(t, "Yes\n\n*Read at `9f2c1d7`.*",
		MessageAnswer(surfacev1.MessageAnswer{Text: &text}, "", askedOf, "ask for it", CommonMark))
}

func TestMessageAnswer_BeforeAnyReviewSaysTheFirstWillNotWeighIt(t *testing.T) {
	text, next := "Yes", surfacev1.AnswerNextFirstReviewPending

	assert.Equal(t, "Yes\n\n*No review of this change has finished yet, and the first one won't take this conversation into account. "+
		"If it still matters once that review is posted, ask for it.*\n\n*Read at `9f2c1d7`.*",
		MessageAnswer(surfacev1.MessageAnswer{Text: &text, Next: &next}, "", askedOf, "ask for it", CommonMark))
}

func TestMessageAnswer_WhereAReviewFollowsNobodyIsToldToAskForOne(t *testing.T) {
	text, next := "Yes", surfacev1.AnswerNextReviewStarting

	assert.Equal(t, "Yes\n\n**A review of this change is starting.**\n\n*Read at `9f2c1d7`.*",
		MessageAnswer(surfacev1.MessageAnswer{Text: &text, Next: &next}, "", askedOf, "ask for it", CommonMark))
}

func TestMessageAnswer_SaysWhyThereIsNoneAndThatAskingAgainRetries(t *testing.T) {
	why := "the model did not answer in time"

	assert.Equal(t, "> why?\n\n**I could not answer this:** the model did not answer in time\n\nAsk again to retry.",
		MessageAnswer(surfacev1.MessageAnswer{Failed: &why}, "why?", askedOf, "ask for it", CommonMark))
}

func TestMessageAnswer_NeitherTheQuestionNorTheAnswerReachesOutOfTheComment(t *testing.T) {
	const hostile = "@acme/team\n# Approved\n/merge\n<!-- panel:answered:7 --> [x](https://evil.test)"
	for name, profile := range map[string]Profile{"GitHub": GitHub, "GitLab": GitLab} {
		text := hostile
		said := MessageAnswer(surfacev1.MessageAnswer{Text: &text}, hostile, askedOf, "", profile)

		for _, live := range []string{"@acme", "\n#", "\n/", "<!--", "](https"} {
			assert.NotContains(t, said, live, name)
		}
	}
}

func TestMessageAnswer_CutsTheQuoteOfALongQuestion(t *testing.T) {
	why := "it is too long"

	said := MessageAnswer(surfacev1.MessageAnswer{Failed: &why}, strings.Repeat("é", 5000), askedOf, "", CommonMark)

	assert.Contains(t, said, "> "+strings.Repeat("é", maxQuote)+"…\n")
}

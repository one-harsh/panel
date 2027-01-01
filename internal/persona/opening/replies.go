package opening

import (
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/review"
)

const RepliesTask = `<assignment role="replies"/>`

type RepliedRisk struct {
	Risk review.RiskFlag
	// The lines it concerns.
	Lines   []Excerpt
	Replies []review.Reply
}

type Replies struct {
	opening []inference.Segment
	shown   []review.CodeRef
}

func PrepareReplies(replied []RepliedRisk, comments []review.Reply) (Replies, error) {
	var concerned []Excerpt
	for _, each := range replied {
		concerned = append(concerned, each.Lines...)
	}
	parts, shown, err := excerptMaterial(kindRiskLines, concerned)
	if err != nil {
		return Replies{}, err
	}
	parts = append(parts, describeSaid(kindComment, "comments", "the change", comments)...)
	for _, each := range replied {
		parts = append(parts, wrap(kindRisk, describeRisk(each.Risk)))
		parts = append(parts, describeSaid(kindReply, "replies", string(each.Risk.ID), each.Replies)...)
	}
	return Replies{opening: []inference.Segment{{Text: strings.Join(parts, "\n\n")}}, shown: shown}, nil
}

func describeRisk(risk review.RiskFlag) string {
	at := make([]string, len(risk.Citations))
	for i, ref := range risk.Citations {
		at[i] = describeRange(ref)
	}
	return string(risk.ID) + "\nAt: " + strings.Join(at, "; ") + "\nRisk: " + risk.Reason
}

func (r Replies) Opening() []inference.Segment {
	return r.opening
}

func (r Replies) Shown() []review.CodeRef {
	return r.shown
}

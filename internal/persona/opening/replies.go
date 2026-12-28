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

func PrepareReplies(replied []RepliedRisk) (Replies, error) {
	var concerned []Excerpt
	for _, each := range replied {
		concerned = append(concerned, each.Lines...)
	}
	parts, shown, err := excerptMaterial(kindRiskLines, concerned)
	if err != nil {
		return Replies{}, err
	}
	for _, each := range replied {
		at := make([]string, len(each.Risk.Citations))
		for i, ref := range each.Risk.Citations {
			at[i] = describeRange(ref)
		}
		id := string(each.Risk.ID)
		parts = append(parts, wrap(kindRisk, id+"\nAt: "+strings.Join(at, "; ")+"\nRisk: "+each.Risk.Reason))
		parts = append(parts, describeSaid(kindReply, "replies", id, each.Replies)...)
	}
	return Replies{opening: []inference.Segment{{Text: strings.Join(parts, "\n\n")}}, shown: shown}, nil
}

func (r Replies) Opening() []inference.Segment {
	return r.opening
}

func (r Replies) Shown() []review.CodeRef {
	return r.shown
}

package declare

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

func TestSubmitAnswer_RestsOnlyOnLinesTheScoutHasRead(t *testing.T) {
	const words = `"severity":"advisory","problem":"It drops the key.","impact":"A retry bills twice.","remedy":"Keep it."`
	reports := func(problem string) string {
		return `"text":"No.","citations":[],"may_change_verdict":false,"problems":[{` + problem + `}]`
	}
	read := `"citations":[{"path":"a.py","start_line":1,"end_line":2}]`
	for name, tc := range map[string]struct {
		answer  string
		want    review.MessageAnswer
		refused string
	}{
		"with code": {answer: `"text":" It carries a key. ","citations":[{"path":"a.py","start_line":1,"end_line":2}],"may_change_verdict":true`,
			want: review.MessageAnswer{Text: "It carries a key.", Citations: []review.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2}}, MayChangeVerdict: true}},
		"with none": {answer: `"text":"No.","citations":[],"may_change_verdict":false`, want: review.MessageAnswer{Text: "No.", Citations: []review.CodeRef{}}},
		"with a problem": {answer: reports(`"lens":"correctness",` + words + `,` + read),
			want: review.MessageAnswer{Text: "No.", Citations: []review.CodeRef{}, Reported: []review.Finding{{
				ID: "7c41e0a-answer-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory, RaisedAt: "head",
				Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "a.py", StartLine: 1, EndLine: 2},
				Substance: review.Substance{Problem: "It drops the key.", Impact: "A retry bills twice.", Remedy: "Keep it."},
				Citations: []review.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2}},
			}}}},
		"a problem no lens can check":      {answer: reports(`"lens":"style",` + words + `,` + read), refused: `no lens of this review is named "style"`},
		"a problem with nothing cited":     {answer: reports(`"lens":"correctness",` + words + `,"citations":[]`), refused: "for problem 1: cite the lines"},
		"a problem on lines it never read": {answer: reports(`"lens":"correctness",` + words + `,"citations":[{"path":"a.py","start_line":3,"end_line":3}]`), refused: "you have not read a.py"},
		"a problem on a backwards range":   {answer: reports(`"lens":"correctness",` + words + `,"citations":[{"path":"a.py","start_line":1,"end_line":2},{"path":"a.py","start_line":2,"end_line":1}]`), refused: "for problem 1: each citation needs"},
		"empty":                            {answer: `"text":" ","citations":[],"may_change_verdict":false`, refused: "text is empty"},
		"too long":                         {answer: `"text":"` + strings.Repeat("w ", 351) + `","citations":[],"may_change_verdict":false`, refused: "text has 351 words"},
		"lines it has not read":            {answer: `"text":"No.","citations":[{"path":"a.py","start_line":3,"end_line":3}],"may_change_verdict":false`, refused: "you have not read a.py"},
		"lines that run nowhere":           {answer: `"text":"No.","citations":[{"path":"a.py","start_line":2,"end_line":1}],"may_change_verdict":false`, refused: "each citation needs"},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().File(mock.Anything, mock.Anything, mock.Anything).Return([]byte("one\ntwo\nthree\n"), nil).Maybe()
			reads := tools.NewReads()
			reads.Mark(review.CodeRef{Path: "a.py", StartLine: 1, EndLine: 2})
			a := NewAnswering(reader, tools.Trees{Standing: review.Standing{Head: "head", MergeBase: "base"}, Base: "tip"}, reads, review.Change{Standing: review.Standing{Head: "head"}}, "7c41e0a9d2b6", []review.Lens{review.LensCorrectness}, logging.Nop())

			_, err := a.SubmitAnswer().Run(t.Context(), json.RawMessage(`{`+tc.answer+`}`))

			got, given := a.Answer()
			assert.Equal(t, tc.refused == "", given)
			assert.Equal(t, given, a.Finished())
			assert.Equal(t, tc.want, got)
			if tc.refused != "" {
				assert.ErrorContains(t, err, tc.refused)
				return
			}
			require.NoError(t, err)
		})
	}
}

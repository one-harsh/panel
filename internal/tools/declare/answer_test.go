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
	for name, tc := range map[string]struct {
		answer  string
		want    review.MessageAnswer
		refused string
	}{
		"with code": {answer: `"text":" It carries a key. ","citations":[{"path":"a.py","start_line":1,"end_line":2}],"may_change_verdict":true`,
			want: review.MessageAnswer{Text: "It carries a key.", Citations: []review.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2}}, MayChangeVerdict: true}},
		"with none":              {answer: `"text":"No.","citations":[],"may_change_verdict":false`, want: review.MessageAnswer{Text: "No.", Citations: []review.CodeRef{}}},
		"empty":                  {answer: `"text":" ","citations":[],"may_change_verdict":false`, refused: "text is empty"},
		"too long":               {answer: `"text":"` + strings.Repeat("w ", 351) + `","citations":[],"may_change_verdict":false`, refused: "text has 351 words"},
		"lines it has not read":  {answer: `"text":"No.","citations":[{"path":"a.py","start_line":3,"end_line":3}],"may_change_verdict":false`, refused: "you have not read a.py"},
		"lines that run nowhere": {answer: `"text":"No.","citations":[{"path":"a.py","start_line":2,"end_line":1}],"may_change_verdict":false`, refused: "each citation needs"},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().File(mock.Anything, mock.Anything, mock.Anything).Return([]byte("one\ntwo\nthree\n"), nil).Maybe()
			reads := tools.NewReads()
			reads.Mark(review.CodeRef{Path: "a.py", StartLine: 1, EndLine: 2})
			a := NewAnswering(reader, tools.Trees{Standing: review.Standing{Head: "head", MergeBase: "base"}, Base: "tip"}, reads, review.Change{}, logging.Nop())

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

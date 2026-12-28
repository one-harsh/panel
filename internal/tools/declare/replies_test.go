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

func TestAnswerRisk_OnlyAReplyThatChecksOutInTheRepositoryWithdraws(t *testing.T) {
	const atBase = `{"path":"docs/a.md","start_line":1,"end_line":2,"at":"base"}`
	for name, tc := range map[string]struct {
		answer  string
		refused string
	}{
		"holds, with a reason":            {answer: `"id":"r1","result":"holds","reason":"Nothing keeps a copy."`},
		"withdrawn on code":               {answer: `"id":"r1","result":"withdrawn","reason":"The ledger keeps them.","citations":[{"path":"a.py","start_line":1,"end_line":2}]`},
		"withdrawn on a document at base": {answer: `"id":"r1","result":"withdrawn","reason":"It was decided.","citations":[` + atBase + `]`},
		"not a risk it was given":         {answer: `"id":"r9","result":"holds","reason":"r"`, refused: `"r9" is not a risk you were given`},
		"another result":                  {answer: `"id":"r1","result":"fixed","reason":"r"`, refused: "must be holds or withdrawn"},
		"no reason":                       {answer: `"id":"r1","result":"holds","reason":" "`, refused: "say in reason"},
		"a long reason":                   {answer: `"id":"r1","result":"holds","reason":"` + strings.Repeat("w ", 81) + `"`, refused: "reason has 81 words"},
		"no citation":                     {answer: `"id":"r1","result":"withdrawn","reason":"r"`, refused: "cite the lines"},
		"no reply it was shown":           {answer: `"id":"r2","result":"withdrawn","reason":"r","citations":[` + atBase + `]`, refused: "you were shown no reply"},
		"lines it has not read":           {answer: `"id":"r1","result":"withdrawn","reason":"r","citations":[{"path":"a.py","start_line":3,"end_line":3}]`, refused: "you have not read a.py"},
		"a document at the head": {answer: `"id":"r1","result":"withdrawn","reason":"r","citations":[` + atBase + `,{"path":"docs/a.md","start_line":1,"end_line":1}]`,
			refused: "docs/a.md lines 1–1 does not count"},
		"a document the change edits": {answer: `"id":"r1","result":"withdrawn","reason":"r","citations":[{"path":"docs/b.md","start_line":1,"end_line":1,"at":"base"}]`,
			refused: "docs/b.md lines 1–1 at the base revision does not count"},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().File(mock.Anything, mock.Anything, mock.Anything).Return([]byte("one\ntwo\nthree\n"), nil).Maybe()
			reads := tools.NewReads()
			for _, path := range []string{"docs/a.md", "docs/b.md"} {
				reads.Mark(review.CodeRef{Path: path, StartLine: 1, EndLine: 2, At: review.SideBase}, review.CodeRef{Path: path, StartLine: 1, EndLine: 2})
			}
			reads.Mark(review.CodeRef{Path: "a.py", StartLine: 1, EndLine: 2})
			a := NewRiskAnswers(reader, tools.Trees{Standing: review.Standing{Head: "head", MergeBase: "base"}, Base: "tip"}, reads, review.Change{},
				[]review.Hunk{{Path: "docs/b.md", NewStart: 9, NewLines: 1}}, map[review.RiskID]int{"r1": 1, "r2": 0}, logging.Nop())

			_, err := a.AnswerRisk().Run(t.Context(), json.RawMessage(`{`+tc.answer+`}`))

			assert.False(t, a.Finished(), "a risk is left without an answer")
			if tc.refused != "" {
				require.ErrorContains(t, err, tc.refused)
				assert.Empty(t, a.Answered())
				return
			}
			require.NoError(t, err)
			assert.Len(t, a.Answered(), 1)
			_, err = a.AnswerRisk().Run(t.Context(), json.RawMessage(`{"id":"r2","result":"holds","reason":"r"}`))
			require.NoError(t, err)
			assert.True(t, a.Finished())
		})
	}
}

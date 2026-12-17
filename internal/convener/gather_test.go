package convener

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

func TestGather_ReadsTheNotesInTheirOrderOnceEachWithTheReadme(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{base: {
		".clinerules/b.md":                "B rules.\n",
		".clinerules/a.md":                "A rules.\n",
		".clinerules/nested/c.md":         "Not read.\n",
		"CLAUDE.md":                       "Claude notes.\n",
		"AGENTS.md":                       "  Claude notes.  \n",
		".github/copilot-instructions.md": "\n",
		"readme.txt":                      "Plain.\n",
		"README.md":                       "# Markdown\n",
	}}, changePatch())

	got, err := gather(t.Context(), reader, trees, nil)

	require.NoError(t, err)
	assert.Equal(t, []opening.Note{
		{Path: "AGENTS.md", Text: "  Claude notes.  \n"},
		{Path: ".clinerules/a.md", Text: "A rules.\n"},
		{Path: ".clinerules/b.md", Text: "B rules.\n"},
	}, got.notes)
	assert.Equal(t, opening.Note{Path: "README.md", Text: "# Markdown\n"}, got.readme)
	assert.ElementsMatch(t, []string{".clinerules/", "CLAUDE.md", "AGENTS.md", ".github/", "readme.txt", "README.md"}, got.listing)
}

// The guidance and notes act as rules, so they are the target's as the review
// started; the listing and README describe the code the change is against.
func TestGather_ReadsTheGuidanceAndNotesAtTheBaseRevisionAndTheRestAtTheMergeBase(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{
		base: {"AGENTS.md": "Keep pricing in app/.\n", "README.md": "# Orders\n"},
		tip:  {"AGENTS.md": "Round every amount.\n", "REVIEW.md": "Check rounding.\n", "README.md": "# Orders, later\n", "docs/later.md": "Later.\n"},
	}, changePatch())

	got, err := gather(t.Context(), reader, tools.Trees{Standing: standing, Base: tip}, nil)

	require.NoError(t, err)
	assert.Equal(t, []opening.Note{{Path: "REVIEW.md", Text: "Check rounding.\n"}}, got.guidance)
	assert.Equal(t, []opening.Note{{Path: "AGENTS.md", Text: "Round every amount.\n"}}, got.notes)
	assert.Equal(t, opening.Note{Path: "README.md", Text: "# Orders\n"}, got.readme)
	assert.ElementsMatch(t, []string{"AGENTS.md", "README.md"}, got.listing)
}

// A REVIEW.md is for the files under it, so only the root's and those above
// a file the review examines can apply.
func TestGather_ReadsTheGuidanceAboveEachExaminedFileFromTheRootDown(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{base: {
		"billing/tax/REVIEW.md": "Round half to even.\n",
		"billing/REVIEW.md":     "Amounts are integers of cents.\n",
		"api/REVIEW.md":         "Every handler checks the caller.\n",
		"REVIEW.md":             "Prefer small changes.\n",
		"docs/REVIEW.md":        "Not above an examined file.\n",
		"app/REVIEW.md":         " \n",
	}}, changePatch())

	got, err := gather(t.Context(), reader, trees, []string{"billing/tax/rates.py", "api/v2/handler.py", "app/orders.py"})

	require.NoError(t, err)
	assert.Equal(t, []opening.Note{
		{Path: "REVIEW.md", Text: "Prefer small changes.\n"},
		{Path: "api/REVIEW.md", Text: "Every handler checks the caller.\n"},
		{Path: "billing/REVIEW.md", Text: "Amounts are integers of cents.\n"},
		{Path: "billing/tax/REVIEW.md", Text: "Round half to even.\n"},
	}, got.guidance)
	assert.Empty(t, got.notApplied)
}

// A monorepo keeps notes beside each package, so those above an examined
// file are read too, the root's first, so what holds for every file is the
// last the opening's cap cuts.
func TestGather_ReadsTheNotesAboveEachExaminedFileFromTheRootDown(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{base: {
		"AGENTS.md":                       "Root notes.\n",
		"billing/tax/CLAUDE.md":           "Tax notes.\n",
		"billing/AGENTS.md":               "Billing notes.\n",
		"billing/.cursor/rules/money.mdc": "Money rules.\n",
		"api/AGENTS.md":                   "Root notes.\n",
		"docs/AGENTS.md":                  "Not above an examined file.\n",
	}}, changePatch())

	got, err := gather(t.Context(), reader, trees, []string{"billing/tax/rates.py", "api/v2/handler.py"})

	require.NoError(t, err)
	assert.Equal(t, []opening.Note{
		{Path: "AGENTS.md", Text: "Root notes.\n"},
		{Path: "billing/AGENTS.md", Text: "Billing notes.\n"},
		{Path: "billing/.cursor/rules/money.mdc", Text: "Money rules.\n"},
		{Path: "billing/tax/CLAUDE.md", Text: "Tax notes.\n"},
	}, got.notes)
}

// Nothing is silently lost: guidance past the cap is left out a whole level
// of directories at a time, from the deepest up, and said in the review.
func TestGather_GuidancePastTheCapIsLeftOutALevelAtATimeFromTheDeepest(t *testing.T) {
	half := strings.Repeat("x", maxGuidanceBytes/2) + "\n"
	examined := []string{"billing/tax/rates.py", "api/handler.py"}
	for name, tc := range map[string]struct {
		tree             map[string]string
		kept, notApplied []string
		from, remedy     string
	}{
		"the deepest level": {
			tree:       map[string]string{"REVIEW.md": "Short.\n", "billing/REVIEW.md": half, "api/REVIEW.md": "Short.\n", "billing/tax/REVIEW.md": half},
			kept:       []string{"REVIEW.md", "api/REVIEW.md", "billing/REVIEW.md"},
			notApplied: []string{"billing/tax/REVIEW.md"},
			from:       "2 directories deep",
			remedy:     "move guidance up to where it applies more broadly, or shorten it",
		},
		"a level whose files fit only in part": {
			tree:       map[string]string{"REVIEW.md": half, "api/REVIEW.md": "Short.\n", "billing/REVIEW.md": half, "billing/tax/REVIEW.md": "Short.\n"},
			kept:       []string{"REVIEW.md"},
			notApplied: []string{"api/REVIEW.md", "billing/REVIEW.md", "billing/tax/REVIEW.md"},
			from:       "1 directory deep",
			remedy:     "move guidance up to where it applies more broadly, or shorten it",
		},
		"the root": {
			tree:       map[string]string{"REVIEW.md": half + half},
			notApplied: []string{"REVIEW.md"},
			from:       "the root down",
			remedy:     "shorten it",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := gather(t.Context(), newReader(t, map[review.Revision]map[string]string{base: tc.tree}, changePatch()), trees, examined)

			require.NoError(t, err)
			var kept, notApplied []string
			for _, note := range got.guidance {
				kept = append(kept, note.Path)
			}
			for _, rule := range got.notApplied {
				notApplied = append(notApplied, rule.File)
				assert.Equal(t, "its guidance", rule.Rule)
				assert.Equal(t, "not followed from "+tc.from+", as the guidance for this change holds 21 KiB and a review follows at most 20 KiB; "+tc.remedy, rule.Reason)
			}
			assert.Equal(t, tc.kept, kept)
			assert.Equal(t, tc.notApplied, notApplied)
		})
	}
}

func TestGather_AProjectWithNoNotesOrReadmeIsGatheredEmpty(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{base: {"main.py": "print(1)\n"}}, changePatch())

	got, err := gather(t.Context(), reader, trees, nil)

	require.NoError(t, err)
	assert.Empty(t, got.notes)
	assert.Equal(t, opening.Note{}, got.readme)
}

func TestGather_AReadmeThatIsNotMarkdownIsReadWhenItIsTheOnlyOne(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{base: {"README.rst": "Orders\n", "README": "Bare\n"}}, changePatch())

	got, err := gather(t.Context(), reader, trees, nil)

	require.NoError(t, err)
	assert.Equal(t, "README", got.readme.Path)
}

func TestGather_AReadThatFailsIsAnError(t *testing.T) {
	broken := errors.New("git is gone")
	for name, setup := range map[string]func(*repository.MockReader){
		"the listing": func(r *repository.MockReader) {
			r.EXPECT().List(mock.Anything, base, "").Return(nil, broken)
		},
		"a guidance file": func(r *repository.MockReader) {
			r.EXPECT().File(mock.Anything, base, "REVIEW.md").Return(nil, broken)
		},
		"a note": func(r *repository.MockReader) {
			r.EXPECT().List(mock.Anything, base, "").Return([]string{"AGENTS.md"}, nil)
			r.EXPECT().File(mock.Anything, base, "AGENTS.md").Return(nil, broken)
		},
		"a directory of notes": func(r *repository.MockReader) {
			r.EXPECT().List(mock.Anything, base, "").Return([]string{".clinerules/"}, nil)
			r.EXPECT().File(mock.Anything, base, mock.Anything).RunAndReturn(func(_ context.Context, _ review.Revision, path string) ([]byte, error) {
				if path == ".clinerules" {
					return nil, repository.ErrNotAFile
				}
				return nil, repository.ErrNotFound
			})
			r.EXPECT().List(mock.Anything, base, ".clinerules").Return(nil, broken)
		},
		"the readme": func(r *repository.MockReader) {
			r.EXPECT().List(mock.Anything, base, "").Return([]string{"README.md"}, nil)
			r.EXPECT().File(mock.Anything, base, "README.md").Return(nil, broken)
			r.EXPECT().File(mock.Anything, base, mock.Anything).Return(nil, repository.ErrNotFound)
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			setup(reader)
			reader.EXPECT().File(mock.Anything, base, mock.Anything).Return(nil, repository.ErrNotFound).Maybe()

			_, err := gather(t.Context(), reader, trees, nil)

			assert.ErrorIs(t, err, broken)
		})
	}
}

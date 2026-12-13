package convener

import (
	"context"
	"errors"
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

	got, err := gather(t.Context(), reader, trees)

	require.NoError(t, err)
	assert.Equal(t, []opening.Note{
		{Path: "AGENTS.md", Text: "  Claude notes.  \n"},
		{Path: ".clinerules/a.md", Text: "A rules.\n"},
		{Path: ".clinerules/b.md", Text: "B rules.\n"},
	}, got.notes)
	assert.Equal(t, opening.Note{Path: "README.md", Text: "# Markdown\n"}, got.readme)
	assert.ElementsMatch(t, []string{".clinerules/", "CLAUDE.md", "AGENTS.md", ".github/", "readme.txt", "README.md"}, got.listing)
}

// The notes act as rules, so they are the target's as the review started,
// a review's own first; the listing and README describe the code the change
// is against.
func TestGather_ReadsTheNotesAtTheBaseRevisionAndTheRestAtTheMergeBase(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{
		base: {"AGENTS.md": "Keep pricing in app/.\n", "README.md": "# Orders\n"},
		tip:  {"AGENTS.md": "Round every amount.\n", "REVIEW.md": "Check rounding.\n", "README.md": "# Orders, later\n", "docs/later.md": "Later.\n"},
	}, changePatch())

	got, err := gather(t.Context(), reader, tools.Trees{Standing: standing, Base: tip})

	require.NoError(t, err)
	assert.Equal(t, []opening.Note{
		{Path: "REVIEW.md", Text: "Check rounding.\n"},
		{Path: "AGENTS.md", Text: "Round every amount.\n"},
	}, got.notes)
	assert.Equal(t, opening.Note{Path: "README.md", Text: "# Orders\n"}, got.readme)
	assert.ElementsMatch(t, []string{"AGENTS.md", "README.md"}, got.listing)
}

func TestGather_AProjectWithNoNotesOrReadmeIsGatheredEmpty(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{base: {"main.py": "print(1)\n"}}, changePatch())

	got, err := gather(t.Context(), reader, trees)

	require.NoError(t, err)
	assert.Empty(t, got.notes)
	assert.Equal(t, opening.Note{}, got.readme)
}

func TestGather_AReadmeThatIsNotMarkdownIsReadWhenItIsTheOnlyOne(t *testing.T) {
	reader := newReader(t, map[review.Revision]map[string]string{base: {"README.rst": "Orders\n", "README": "Bare\n"}}, changePatch())

	got, err := gather(t.Context(), reader, trees)

	require.NoError(t, err)
	assert.Equal(t, "README", got.readme.Path)
}

func TestGather_AReadThatFailsIsAnError(t *testing.T) {
	broken := errors.New("git is gone")
	for name, setup := range map[string]func(*repository.MockReader){
		"the listing": func(r *repository.MockReader) {
			r.EXPECT().List(mock.Anything, base, "").Return(nil, broken)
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

			_, err := gather(t.Context(), reader, trees)

			assert.ErrorIs(t, err, broken)
		})
	}
}

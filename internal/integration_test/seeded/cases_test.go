package seeded

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Costs nothing, so it runs with every test: a planted place that drifted
// from its file would otherwise show up only as a puzzling miss, after the
// money for the run was spent.
func TestCases_EveryCaseIsWellFormed(t *testing.T) {
	cases, err := os.ReadDir("testdata")
	require.NoError(t, err)
	require.NotEmpty(t, cases)
	for _, entry := range cases {
		t.Run(entry.Name(), func(t *testing.T) {
			expect := loadExpect(t, entry.Name())
			root := filepath.Join("testdata", entry.Name())
			assert.DirExists(t, filepath.Join(root, "base"))
			assert.DirExists(t, filepath.Join(root, "change"))
			assert.NotEmpty(t, strings.TrimSpace(expect.Description), "a change says what it sets out to do")
			assert.True(t, len(expect.Planted) > 0 || len(expect.Unwanted) > 0 || expect.Risk != nil || expect.NothingBlocks, "a case expects something")
			// Every file under a case becomes part of the change reviewed, so a
			// cache a tool wrote while checking the case would be reviewed too.
			require.NoError(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				assert.False(t, entry.IsDir() && entry.Name() == "__pycache__", "%s is a cache, not part of the case", path)
				return nil
			}))
			// A blank word is in every text, so a case with one would count
			// any remark as naming what it expects.
			if expect.Risk != nil {
				for _, word := range expect.Risk.Mentions {
					assert.NotEmpty(t, strings.TrimSpace(word), "the risk's mentions hold a blank word")
				}
			}
			for _, unwanted := range expect.Unwanted {
				require.NotEmpty(t, unwanted.Mentions, "%s: with no mentions, every finding is unwanted", unwanted.ID)
				wellWorded(t, unwanted.ID, unwanted.Mentions)
			}
			for _, planted := range expect.Planted {
				require.True(t, len(planted.Places) > 0 || len(planted.Mentions) > 0, "%s: with neither places nor mentions, every finding is this issue", planted.ID)
				wellWorded(t, planted.ID, planted.Mentions)
				for _, place := range planted.Places {
					content := fileAtHead(t, root, place.Path)
					if place.Lines == [2]int{} {
						continue
					}
					lines := strings.Count(content, "\n")
					assert.True(t, 1 <= place.Lines[0] && place.Lines[0] <= place.Lines[1] && place.Lines[1] <= lines,
						"%s: %s lines %v lie outside its %d lines", planted.ID, place.Path, place.Lines, lines)
				}
			}
		})
	}
}

func wellWorded(t *testing.T, id string, mentions [][]string) {
	t.Helper()
	for _, words := range mentions {
		assert.NotEmpty(t, words, "%s: a group of mentions with no words", id)
		for _, word := range words {
			assert.NotEmpty(t, strings.TrimSpace(word), "%s: its mentions hold a blank word", id)
		}
	}
}

// The change's copy of a file if it writes one, the base's otherwise.
func fileAtHead(t *testing.T, root, path string) string {
	t.Helper()
	for _, side := range []string{"change", "base"} {
		if content, err := os.ReadFile(filepath.Join(root, side, path)); err == nil {
			return string(content)
		}
	}
	t.Fatalf("%s is in neither the change nor the base", path)
	return ""
}

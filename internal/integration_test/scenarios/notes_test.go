package scenarios

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
)

// A monorepo keeps notes beside each package: those above a changed file
// reach every persona that examines it, after the root's, and those above no
// changed file do not.
func TestCommand_NotesAboveTheChangedFilesReachThePersonas(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{
		"app/CLAUDE.md":  "Orders are priced in cents.\n",
		"docs/AGENTS.md": "Notes above no changed file.\n",
	})
	settingsPath, _ := operatorSettingsWith(t, "")
	s, _ := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{})
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath}, &bytes.Buffer{}, &stderr, wired(m.Provider, s))

	require.Equal(t, 0, code, stderr.String())
	scout := m.Requests(integration_test.ScoutTask)
	lens := m.Requests(integration_test.LensTask(review.LensCorrectness, "p1"))
	require.NotEmpty(t, scout)
	require.NotEmpty(t, lens)
	for name, text := range map[string]string{"the Scout": openingText(scout[0]), "a Specialist": openingText(lens[0])} {
		t.Run(name, func(t *testing.T) {
			inOrder(t, text,
				"AGENTS.md, at the base revision\n\nKeep pricing in app/.",
				"app/CLAUDE.md, at the base revision\n\nOrders are priced in cents.",
			)
			assert.NotContains(t, text, "Notes above no changed file.")
		})
	}
}

package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
)

func TestConformanceCodex_Review(t *testing.T) {
	dir := os.Getenv("PANEL_CODEX_REVIEW")
	if os.Getenv("PANEL_CONFORMANCE") == "" || dir == "" {
		t.Skip("requires a local review fixture")
	}
	reader := repository.NewGit(dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, os.Getenv("PANEL_CODEX_HEAD"))
	require.NoError(t, err)
	base, err := reader.Resolve(ctx, os.Getenv("PANEL_CODEX_BASE"))
	require.NoError(t, err)
	description, err := os.ReadFile(os.Getenv("PANEL_CODEX_DESCRIPTION"))
	require.NoError(t, err)
	c := convener.New(convener.Config{
		Runner: codexProbe{t: t}, Reader: reader, Gate: gate.Gate{}, Logger: logging.Nop(),
		Model: settings.Model{Name: "gpt-6.2-sol"}, Budget: settings.Budget{TokenCap: 800000, TimeLimit: 20 * time.Minute},
		CacheLifetime: 5 * time.Minute, OutputCeiling: 128000,
	})
	artifact, err := c.Review(ctx, convener.Request{BaseRevision: base, Change: review.Change{
		Repository: "one-harsh/panel", Standing: review.Standing{Head: head, MergeBase: base, Target: "main"}, Description: string(description),
	}})
	require.NoError(t, err)
	data, err := json.MarshalIndent(artifact, "", "  ")
	require.NoError(t, err)
	path := filepath.Join(os.Getenv("PANEL_CODEX_OUTPUT"), string(head)+".json")
	require.NoError(t, os.WriteFile(path, data, 0600))
	t.Logf("%s: %s %s", head, artifact.Verdict.Outcome, path)
}

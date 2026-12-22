package contract_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

const (
	head      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mergeBase = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var change = surfacev1.Change{Repository: "shop", Head: head, MergeBase: mergeBase, Target: "main"}

func built(t *testing.T) string {
	program := filepath.Join(t.TempDir(), "panel-terminal")
	build := exec.Command("go", "build", "-o", program, "../../cmd/panel-terminal")
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	return program
}

type session struct {
	calling *client.Client
	program *exec.Cmd
	stderr  *strings.Builder
}

func start(t *testing.T, program string, args ...string) *session {
	cmd := exec.Command(program, args...)
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	stderr := &strings.Builder{}
	cmd.Stderr = stderr
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	calling, err := client.New(jsonrpc.NewStream(stdout, stdin), client.Options{Timeout: 30 * time.Second})
	require.NoError(t, err)
	return &session{calling: calling, program: cmd, stderr: stderr}
}

func (s *session) end(t *testing.T) error {
	require.NoError(t, s.calling.Close(context.Background()))
	exited := make(chan error, 1)
	go func() { exited <- s.program.Wait() }()
	select {
	case err := <-exited:
		return err
	case <-time.After(30 * time.Second):
		require.FailNow(t, "panel-terminal did not exit once its input closed", s.stderr.String())
		return nil
	}
}

func handedOver(t *testing.T, dir string) []string {
	description := filepath.Join(dir, "description")
	require.NoError(t, os.WriteFile(description, []byte("Round every amount."), 0o600))
	return []string{
		"--repository", "shop", "--head", head, "--merge-base", mergeBase, "--target", "main",
		"--description", description, "--out", filepath.Join(dir, "out"),
	}
}

var review = surfacev1.Publication{
	Verdict:         surfacev1.Verdict{Outcome: surfacev1.OutcomeApprovableClean, Holds: []surfacev1.Outcome{surfacev1.OutcomeApprovableClean}},
	Risks:           []surfacev1.Risk{},
	Shortfalls:      []surfacev1.Shortfall{},
	Findings:        []surfacev1.Finding{},
	Excluded:        []surfacev1.Exclusion{},
	RulesNotApplied: []surfacev1.RuleNotApplied{},
	Usage:           []surfacev1.PersonaUsage{},
}

func TestSession_TheChangeHandedOverIsReadBackAndItsReviewLaidOutInFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	report := filepath.Join(dir, "report.md")
	s := start(t, built(t), append(handedOver(t, dir), "--report", report)...)

	initialized, err := s.calling.Initialize(ctx, surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "shop", Change: head})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.Version1, initialized.Version)
	read, err := s.calling.ReadChange(ctx)
	require.NoError(t, err)
	assert.Equal(t, surfacev1.ReadChangeResult{Change: change, Description: "Round every amount."}, read)
	stands, err := s.calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: true, Now: &change}, stands)
	_, err = s.calling.Publish(ctx, surfacev1.PublishParams{Key: "k", Change: change, Review: review,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}})
	require.NoError(t, err)
	require.NoError(t, s.end(t), s.stderr.String())

	out, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Contains(t, string(out), "Approvable")
	assert.NotContains(t, string(out), "\x1b", "laid out plain unless --terminal")
	markdown, err := os.ReadFile(report)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(markdown), "# Approvable"), string(markdown))
}

// The adapter speaks 1.1 where Panel offers it, and lays out the closed
// findings under their count; at 1.0 they never cross.
func TestSession_ClosedFindingsAreLaidOutOnlyInASessionThatHasThem(t *testing.T) {
	program := built(t)
	for _, tc := range []struct {
		offered []surfacev1.Version
		agreed  surfacev1.Version
		shown   bool
	}{
		{[]surfacev1.Version{surfacev1.Version1, surfacev1.Version1_1}, surfacev1.Version1_1, true},
		{[]surfacev1.Version{surfacev1.Version1}, surfacev1.Version1, false},
	} {
		t.Run(string(tc.agreed), func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			s := start(t, program, handedOver(t, dir)...)
			initialized, err := s.calling.Initialize(ctx, surfacev1.InitializeParams{Versions: tc.offered, Repository: "shop", Change: head})
			require.NoError(t, err)
			assert.Equal(t, tc.agreed, initialized.Version)
			closed := review
			closed.Closed = []surfacev1.ClosedFinding{{ID: "41ab000-p1-tests-1", Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindChange},
				Problem: "Rounding is not tested.", Cause: surfacev1.ClosedFindingCauseFixed, At: &change.MergeBase}}

			_, err = s.calling.Publish(ctx, surfacev1.PublishParams{Key: "k", Change: change, Review: closed,
				Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}})

			require.NoError(t, err)
			require.NoError(t, s.end(t), s.stderr.String())
			out, err := os.ReadFile(filepath.Join(dir, "out"))
			require.NoError(t, err)
			assert.Equal(t, tc.shown, strings.Contains(string(out), "1 earlier finding closed"), string(out))
		})
	}
}

func TestSession_ASessionForAnotherChangeIsRefused(t *testing.T) {
	s := start(t, built(t), handedOver(t, t.TempDir())...)

	_, err := s.calling.Initialize(context.Background(), surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "shop", Change: "f00"})

	var notOurs *surfacev1.NotThisAdapters
	assert.ErrorAs(t, err, &notOurs)
	assert.NoError(t, s.end(t), s.stderr.String())
}

func TestSession_AReviewOfAnotherChangeIsRefusedAcrossThePipes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := start(t, built(t), handedOver(t, dir)...)
	_, err := s.calling.Initialize(ctx, surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "shop", Change: head})
	require.NoError(t, err)
	other := change
	other.Head = surfacev1.Revision(strings.Repeat("c", 40))

	_, err = s.calling.Publish(ctx, surfacev1.PublishParams{Key: "k", Change: other, Review: review,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}})

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Published)
	assert.NoError(t, s.end(t), s.stderr.String())
	assert.NoFileExists(t, filepath.Join(dir, "out"))
}

func TestProgram_AChangeHandedOverInPartIsMisuse(t *testing.T) {
	args := handedOver(t, t.TempDir())

	cmd := exec.Command(built(t), args[2:]...)
	cmd.Stdin = strings.NewReader("")
	output, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 2, exit.ExitCode())
	assert.Contains(t, string(output), "--repository is required")
}

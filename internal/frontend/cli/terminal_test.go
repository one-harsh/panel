package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestLocate_PanelTerminalIsBesideTheExecutableALinkLeadsTo(t *testing.T) {
	built := t.TempDir()
	panel := filepath.Join(built, "panel")
	require.NoError(t, os.WriteFile(panel, nil, 0o700))
	link := filepath.Join(t.TempDir(), "panel")
	require.NoError(t, os.Symlink(panel, link))
	resolved, err := filepath.EvalSymlinks(built)
	require.NoError(t, err)
	executable := func() (string, error) { return link, nil }

	onUnix, err := locate(executable, "linux", "panel-terminal")
	require.NoError(t, err)
	onWindows, err := locate(executable, "windows", "panel-terminal")
	require.NoError(t, err)

	assert.Equal(t, filepath.Join(resolved, "panel-terminal"), onUnix)
	assert.Equal(t, filepath.Join(resolved, "panel-terminal.exe"), onWindows)
}

func TestLocate_AnExecutableThatCannotBeFoundIsAnError(t *testing.T) {
	_, err := locate(func() (string, error) { return "", errors.New("no /proc") }, "linux", "panel-terminal")
	assert.ErrorContains(t, err, "no /proc")

	_, err = locate(func() (string, error) { return filepath.Join(t.TempDir(), "gone"), nil }, "linux", "panel-terminal")
	assert.Error(t, err)
}

func TestLocateCompanion_RequiresTheProgramBesidePanel(t *testing.T) {
	dir := t.TempDir()
	panel := filepath.Join(dir, "panel")
	require.NoError(t, os.WriteFile(panel, nil, 0o700))
	executable := func() (string, error) { return panel, nil }

	_, err := locateCompanion(executable, "codex")
	assert.ErrorContains(t, err, "install it beside panel")
}

func TestWire_ACompanionIsGivenTheTranscript(t *testing.T) {
	program, err := locate(os.Executable, runtime.GOOS, "panel-codex")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(program, nil, 0o700))
	t.Cleanup(func() { _ = os.Remove(program) })
	transcript, logger := persona.NewMockTranscript(t), logging.Nop()

	wiring, err := wire(settings.Settings{
		Providers: map[string]settings.Provider{"main": {Companion: "codex"}},
		Model:     settings.Model{Provider: "main"},
	}, &bytes.Buffer{}, logger)

	require.NoError(t, err)
	assert.Equal(t, persona.Companion{Command: program, Logger: logger, Transcript: transcript}, wiring.Runner(transcript))
}

func TestBesidePanel_APanelThatCannotFindItselfStartsNothing(t *testing.T) {
	_, err := besidePanel{executable: func() (string, error) { return "", errors.New("no /proc") }, stderr: &bytes.Buffer{}}.
		Launch(t.Context(), nil, logging.Nop())

	assert.ErrorContains(t, err, "finding panel-terminal beside panel: no /proc")
}

func TestTerminalAt_AProgramThatIsNotThereIsNamedWithTheWayAroundIt(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "panel-terminal")

	_, err := TerminalAt(missing, &bytes.Buffer{}).Launch(t.Context(), nil, logging.Nop())

	assert.EqualError(t, err, "there is no panel-terminal at "+missing+" to show the review: build it beside panel, or publish to a surface adapter with --surface")
	assert.NotErrorAs(t, err, &misuse{}, "a missing program is no misuse of the command")
}

func TestDisplayFor_AnythingButATerminalIsPlain(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "out")
	require.NoError(t, err)

	assert.Equal(t, display{}, displayFor(&bytes.Buffer{}))
	assert.Equal(t, display{}, displayFor(file))
}

var handedChange = review.Change{
	Repository:  "orders",
	Standing:    review.Standing{Head: head, MergeBase: base, Target: "main"},
	Description: "Name the amount",
}

func TestHandover_TheChangeAsObtainedAndHowToLayItOut(t *testing.T) {
	plain := handover{change: handedChange, description: "/tmp/p/description", out: "/tmp/p/report"}
	changeArgs := []string{"--repository", "orders", "--head", string(head), "--merge-base", string(base), "--target", "main",
		"--description", "/tmp/p/description", "--out", "/tmp/p/report"}

	assert.Equal(t, changeArgs, plain.args())

	full := plain
	full.report = "review.md"
	full.display = display{terminal: true, width: 100, dark: true}
	assert.Equal(t, append(append([]string{}, changeArgs...), "--report", "review.md", "--terminal", "--width", "100", "--background", "dark"), full.args())

	full.display.dark = false
	assert.Equal(t, "light", full.args()[len(full.args())-1])
}

func TestRefusedIsMisuse_OnlyARefusalOfTheChangeIsTheCommandsFault(t *testing.T) {
	refused := &surfacev1.NotThisAdapters{Message: "this adapter was handed orders at a4d73d6e"}
	broken := errors.New("panel-terminal exited")

	assert.ErrorAs(t, refusedIsMisuse(refused), &misuse{})
	assert.ErrorIs(t, refusedIsMisuse(refused), refused)
	assert.NotErrorAs(t, refusedIsMisuse(broken), &misuse{})
}

func terminal(t *testing.T, launcher Launcher) *terminalSource {
	reader, worktree := reading(t, repository.Status{})
	return &terminalSource{
		checkout: &checkout{reader: reader, worktree: worktree, dir: "/work/orders", options: committed(), warn: &bytes.Buffer{}},
		launcher: launcher,
		reader:   reader,
		options:  committed(),
		logger:   logging.Nop(),
		out:      &bytes.Buffer{},
	}
}

func TestTerminalSource_TheChangeIsHandedOverInPrivateFilesRemovedOnClose(t *testing.T) {
	launcher := NewMockLauncher(t)
	var handed []string
	launcher.EXPECT().Launch(mock.Anything, mock.Anything, mock.Anything).Run(func(_ context.Context, args []string, _ *logging.Logger) {
		handed = args
	}).Return(nil, errors.New("panel-terminal would not start")).Once()
	source := terminal(t, launcher)

	_, _, err := source.Read(t.Context())

	require.ErrorContains(t, err, "panel-terminal would not start")
	require.Len(t, handed, 12)
	description := handed[9]
	assert.Equal(t, filepath.Join(source.private, "description"), description)
	assert.Equal(t, filepath.Join(source.private, "report"), handed[11])
	written, err := os.ReadFile(description)
	require.NoError(t, err)
	assert.Equal(t, "Name the amount\n\nAdd message Y\n\nFor the service.", string(written))
	info, err := os.Stat(description)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the description quotes the change")
	dir, err := os.Stat(source.private)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())

	require.NoError(t, source.Close(t.Context()))

	assert.NoDirExists(t, source.private, "removed though nothing was reviewed")
}

func TestTerminalSource_AChangeThatCannotBeObtainedStartsNothingAndLeavesNothing(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return("", repository.ErrUnknownRef)
	source := terminal(t, NewMockLauncher(t))
	source.checkout.reader = reader

	_, _, err := source.Read(t.Context())

	require.ErrorAs(t, err, &misuse{})
	assert.Empty(t, source.private)
	assert.NoError(t, source.Close(t.Context()))
}

func laidOut(t *testing.T, report string) string {
	path := filepath.Join(t.TempDir(), "report")
	require.NoError(t, os.WriteFile(path, []byte(report), 0o600))
	return path
}

func TestTerminalPublisher_CopiesTheReportAsLaidOutThenSaysTheHeadHasMoved(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return("1a2b3c4d5e6f7a8b", nil)
	var out bytes.Buffer
	report := "\x1b[1mBlocked\x1b[0m\n  laid out\n"
	publisher := &terminalPublisher{relay: publishing(t), reader: reader, ref: "HEAD", reviewed: head, laidOut: laidOut(t, report), out: &out}

	err := publisher.Publish(t.Context(), artifact)

	require.NoError(t, err)
	assert.Equal(t, report+"\nHEAD has moved to 1a2b3c4d5e6f since; this review is of a4d73d6e1f2b.\n", out.String(),
		"the report byte for byte, and the notice after it")
}

func TestTerminalPublisher_SaysNothingMoreWhenTheHeadHasNotMoved(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, "HEAD").Return(head, nil)
	var out bytes.Buffer
	publisher := &terminalPublisher{relay: publishing(t), reader: reader, ref: "HEAD", reviewed: head, laidOut: laidOut(t, "Approvable\n"), out: &out}

	require.NoError(t, publisher.Publish(t.Context(), artifact))

	assert.Equal(t, "Approvable\n", out.String())
}

func TestTerminalPublisher_NothingIsShownOfAReviewNotPublished(t *testing.T) {
	relay := NewMockPublisher(t)
	relay.EXPECT().Publish(mock.Anything, artifact).Return(herald.ErrOutdated).Once()
	var out bytes.Buffer
	publisher := &terminalPublisher{relay: relay, reader: repository.NewMockReader(t), ref: "HEAD", reviewed: head, laidOut: laidOut(t, "Blocked\n"), out: &out}

	err := publisher.Publish(t.Context(), artifact)

	assert.ErrorIs(t, err, herald.ErrOutdated)
	assert.Empty(t, out.String())
}

func TestTerminalPublisher_AReportThatIsNotThereIsAnError(t *testing.T) {
	publisher := &terminalPublisher{relay: publishing(t), reader: repository.NewMockReader(t), ref: "HEAD", reviewed: head,
		laidOut: filepath.Join(t.TempDir(), "report"), out: &bytes.Buffer{}}

	err := publisher.Publish(t.Context(), artifact)

	assert.ErrorContains(t, err, "the report panel-terminal laid out")
}

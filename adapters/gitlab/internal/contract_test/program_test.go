package contract_test

import (
	"context"
	"io"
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

func built(t *testing.T) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), "panel-gitlab")
	output, err := exec.Command("go", "build", "-o", program, "../../cmd/panel-gitlab").CombinedOutput()
	require.NoError(t, err, string(output))
	return program
}

func TestProgram_NoTokenFileIsMisuse(t *testing.T) {
	cmd := exec.Command(built(t))
	cmd.Stdin = strings.NewReader("")
	output, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, string(output))
	assert.Equal(t, 2, exit.ExitCode())
	assert.Contains(t, string(output), "--token-file is required")
}

// The base URL is a closed port on this machine, so initialize fails without
// reaching a GitLab.
func TestProgram_DeletesItsTokenFileNeverWritesTheTokenAndEndsWithItsInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(token+"\n"), 0o600))
	cmd := exec.Command(built(t), "--token-file", path, "--base-url", "https://127.0.0.1:1")
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	var written, stderr strings.Builder
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Start())
	calling, err := client.New(jsonrpc.NewStream(io.TeeReader(stdout, &written), stdin), client.Options{Timeout: 30 * time.Second})
	require.NoError(t, err)

	_, err = calling.Initialize(context.Background(), asked)
	assert.NoFileExists(t, path)
	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
	require.NoError(t, calling.Close(context.Background()))
	require.NoError(t, cmd.Wait(), stderr.String())

	assert.Contains(t, stderr.String(), "panel-gitlab: GET 127.0.0.1:1/api/v4/projects/")
	assert.NotContains(t, written.String()+stderr.String(), token)
}

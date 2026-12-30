package contract_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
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
	program := filepath.Join(t.TempDir(), "panel-github")
	build := exec.Command("go", "build", "-o", program, "../../cmd/panel-github")
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	return program
}

func misused(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(built(t), args...)
	cmd.Stdin = strings.NewReader("")
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, string(output))
	assert.Equal(t, 2, exit.ExitCode())
	return string(output)
}

func TestProgram_AMissingKeyFileIsMisuse(t *testing.T) {
	output := misused(t, "--app-id", "42", "--key", "[file:"+filepath.Join(t.TempDir(), "absent.pem")+"]")

	assert.Contains(t, output, "--key")
	assert.Contains(t, output, "absent.pem")
}

func TestProgram_AnAppIdThatIsNotOneIsMisuse(t *testing.T) {
	output := misused(t, "--app-id", "panel", "--key", "[env:K]")

	assert.Contains(t, output, "--app-id")
}

func TestProgram_AKeyFileThatIsNotAKeyIsRefusedWithoutQuotingIt(t *testing.T) {
	secret := "s3cr3t-not-a-key-but-private"
	path := filepath.Join(t.TempDir(), "app.pem")
	held := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte(secret)})
	require.NoError(t, os.WriteFile(path, held, 0o600))

	output := misused(t, "--app-id", "42", "--key", "[file:"+path+"]")

	assert.Contains(t, output, "--key")
	assert.NotContains(t, output, secret)
	noKeyMaterial(t, output, held)
	assert.NoFileExists(t, path, "deleted once read, even when it holds no key")
}

// No GitHub is reached: the API named is a closed port on this machine, so
// the session fails at initialize, the furthest a credential could leak.
func TestProgram_TheKeyNeverAppearsInWhatItWrites(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	encoded := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	path := filepath.Join(t.TempDir(), "app.pem")
	require.NoError(t, os.WriteFile(path, encoded, 0o600))

	cmd := exec.Command(built(t), "--app-id", "42", "--key", "[file:"+path+"]", "--api-url", "https://127.0.0.1:1")
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	var written strings.Builder
	require.NoError(t, cmd.Start())
	assert.Eventually(t, func() bool {
		_, err := os.Stat(path)
		return os.IsNotExist(err)
	}, 30*time.Second, 10*time.Millisecond, "the key file is deleted once read")
	calling, err := client.New(jsonrpc.NewStream(io.TeeReader(stdout, &written), stdin), client.Options{Timeout: 30 * time.Second})
	require.NoError(t, err)

	_, err = calling.Initialize(context.Background(), surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"})
	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
	require.NoError(t, calling.Close(context.Background()))
	require.NoError(t, cmd.Wait(), stderr.String())

	all := written.String() + stderr.String() + failed.Message
	noKeyMaterial(t, all, encoded)
	assert.NotContains(t, all, "eyJ", "no JWT")
}

// Every line of the key's base64 body, and the body joined, so no part of it
// passes unseen whatever width it was wrapped at.
func noKeyMaterial(t *testing.T, written string, encoded []byte) {
	t.Helper()
	var body []string
	for _, line := range strings.Split(strings.TrimSpace(string(encoded)), "\n") {
		if !strings.HasPrefix(line, "-----") {
			body = append(body, line)
			assert.NotContains(t, written, line)
		}
	}
	require.NotEmpty(t, body)
	assert.NotContains(t, written, strings.Join(body, ""))
}

package persona

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
)

func TestTranscriptFile_WritesOneWholeEntryPerLineFromManyPersonas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.jsonl")
	file, err := CreateTranscriptFile(path)
	require.NoError(t, err)

	var wg sync.WaitGroup
	for persona := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for turn := 1; turn <= 50; turn++ {
				assert.NoError(t, file.Record(Entry{Event: EventSent, Persona: fmt.Sprintf("p%d", persona), Turn: turn,
					Blocks: []Block{{Kind: inference.BlockText, Text: "some text that is long enough to interleave if lines were split"}}}))
			}
		}()
	}
	wg.Wait()
	require.NoError(t, file.Close())

	opened, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = opened.Close() }()
	lines := 0
	scanner := bufio.NewScanner(opened)
	for scanner.Scan() {
		var entry Entry
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &entry))
		lines++
	}
	require.NoError(t, scanner.Err())
	assert.Equal(t, 400, lines)
}

func TestTranscriptFile_OnlyItsOwnerMayReadIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.jsonl")
	file, err := CreateTranscriptFile(path)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestTranscriptFile_NeverWritesOverAnotherReviewsTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.jsonl")
	require.NoError(t, os.WriteFile(path, []byte("earlier\n"), 0o600))

	_, err := CreateTranscriptFile(path)

	assert.ErrorIs(t, err, os.ErrExist)
	kept, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "earlier\n", string(kept))
}

func TestTranscriptFile_RefusesAnEntryOnceClosed(t *testing.T) {
	file, err := CreateTranscriptFile(filepath.Join(t.TempDir(), "review.jsonl"))
	require.NoError(t, err)
	require.NoError(t, file.Close())
	require.NoError(t, file.Close())

	assert.EqualError(t, file.Record(Entry{Event: EventEnd}), "transcript: the file is closed")
}

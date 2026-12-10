package history

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const head = review.Revision("head")

func run(t *testing.T, tool tools.Tool, input string) (string, error) {
	t.Helper()
	return tool.Run(t.Context(), json.RawMessage(input))
}

func TestToolset_EveryToolReadsAndTakesAJSONObject(t *testing.T) {
	s := New(repository.NewMockReader(t), head)
	for _, tool := range []tools.Tool{s.FileHistory()} {
		assert.Equal(t, tools.KindRead, tool.Kind, tool.Definition.Name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.Definition.InputSchema, &schema), tool.Definition.Name)
		assert.Equal(t, "object", schema["type"], tool.Definition.Name)
	}
}

func TestFileHistory_ListsCommitsUpToItsLimit(t *testing.T) {
	reader := repository.NewMockReader(t)
	s := New(reader, head)
	reader.EXPECT().History(mock.Anything, head, "a.go", defaultHistory).Return([]repository.Commit{
		{Revision: "0123456789abcdef", Date: "2026-12-08T10:00:00Z", Author: "Ada", Subject: "Fix the bound"},
	}, nil)
	reader.EXPECT().History(mock.Anything, head, "a.go", maxHistory).Return(nil, nil)

	shown, err := run(t, s.FileHistory(), `{"path":"./a.go"}`)
	require.NoError(t, err)
	assert.Equal(t, "0123456789ab 2026-12-08T10:00:00Z Ada: Fix the bound\n", shown)

	shown, err = run(t, s.FileHistory(), `{"path":"a.go","limit":500}`)
	require.NoError(t, err)
	assert.Equal(t, "No commit up to the change's head changed a.go.", shown)
}

func TestFileHistory_SaysWhyNothingCameBack(t *testing.T) {
	reader := repository.NewMockReader(t)
	s := New(reader, head)
	reader.EXPECT().History(mock.Anything, head, "a.go", defaultHistory).Return(nil, assert.AnError)

	_, err := run(t, s.FileHistory(), `{"path":"a.go"}`)
	assert.ErrorIs(t, err, assert.AnError)

	_, err = run(t, s.FileHistory(), `{"path":1}`)
	assert.ErrorContains(t, err, "not what file_history takes")
}

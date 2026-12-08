package settings

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const complete = `
model:
  name: some-model
  endpoint: https://models.example.com
  credential_env: PANEL_MODEL_KEY
budget:
  token_cap: 400000
`

func TestLocate_GivenPathWinsOverTheEnvironment(t *testing.T) {
	source := NewMockSource(t)

	path, err := Locate("given.yaml", source)

	require.NoError(t, err)
	assert.Equal(t, "given.yaml", path)
}

func TestLocate_FallsBackToTheEnvironment(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().LookupEnv(PathEnv).Return("from-env.yaml", true)

	path, err := Locate("", source)

	require.NoError(t, err)
	assert.Equal(t, "from-env.yaml", path)
}

func TestLocate_NoPathAnywhereIsAnError(t *testing.T) {
	for name, found := range map[string]bool{"unset": false, "set but empty": true} {
		t.Run(name, func(t *testing.T) {
			source := NewMockSource(t)
			source.EXPECT().LookupEnv(PathEnv).Return("", found)

			_, err := Locate("", source)

			assert.ErrorContains(t, err, PathEnv)
		})
	}
}

func TestLoad_ReadsEverySettingAndResolvesTheCredential(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(complete), nil)
	source.EXPECT().LookupEnv("PANEL_MODEL_KEY").Return("s3cret", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Equal(t, "some-model", loaded.Model.Name)
	assert.Equal(t, "https://models.example.com", loaded.Model.Endpoint)
	assert.Equal(t, 400000, loaded.Budget.TokenCap)
	assert.Equal(t, "s3cret", loaded.Model.Credential.Reveal())
}

func TestLoad_EndpointIsOptional(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().ReadFile("panel.yaml").Return([]byte("model: {name: m, credential_env: KEY}\nbudget: {token_cap: 1}\n"), nil)
	source.EXPECT().LookupEnv("KEY").Return("s3cret", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Empty(t, loaded.Model.Endpoint)
}

// Unreadable is never absent.
func TestLoad_AFileThatCannotBeReadIsAnError(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().ReadFile("panel.yaml").Return(nil, errors.New("permission denied"))

	_, err := Load("panel.yaml", source)

	assert.ErrorContains(t, err, "panel.yaml")
	assert.ErrorContains(t, err, "permission denied")
}

func TestLoad_RejectsWhatIsMissingOrMalformed(t *testing.T) {
	cases := map[string]struct {
		file string
		want string
	}{
		"not YAML":             {"model: [", "panel.yaml"},
		"an unknown setting":   {"model: {name: m, credential_env: KEY, colour: blue}\nbudget: {token_cap: 1}\n", "colour"},
		"no model name":        {"model: {credential_env: KEY}\nbudget: {token_cap: 1}\n", "model.name"},
		"no credential source": {"model: {name: m}\nbudget: {token_cap: 1}\n", "model.credential_env"},
		"a relative endpoint":  {"model: {name: m, credential_env: KEY, endpoint: models/v1}\nbudget: {token_cap: 1}\n", "model.endpoint"},
		"no budget cap":        {"model: {name: m, credential_env: KEY}\n", "budget.token_cap"},
		"a negative cap":       {"model: {name: m, credential_env: KEY}\nbudget: {token_cap: -5}\n", "budget.token_cap"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			source := NewMockSource(t)
			source.EXPECT().ReadFile("panel.yaml").Return([]byte(tc.file), nil)

			_, err := Load("panel.yaml", source)

			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestLoad_ACredentialThatIsNotSetIsAnError(t *testing.T) {
	for name, found := range map[string]bool{"unset": false, "set but empty": true} {
		t.Run(name, func(t *testing.T) {
			source := NewMockSource(t)
			source.EXPECT().ReadFile("panel.yaml").Return([]byte(complete), nil)
			source.EXPECT().LookupEnv("PANEL_MODEL_KEY").Return("", found)

			_, err := Load("panel.yaml", source)

			assert.ErrorContains(t, err, "PANEL_MODEL_KEY")
		})
	}
}

func TestSecret_NeverPrintsItself(t *testing.T) {
	loaded := Settings{Model: Model{Name: "m", Credential: Secret("s3cret")}}

	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		assert.NotContains(t, fmt.Sprintf(format, loaded), "s3cret", format)
		assert.NotContains(t, fmt.Sprintf(format, loaded.Model.Credential), "s3cret", format)
	}
}

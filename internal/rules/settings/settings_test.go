package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
)

const complete = `
providers:
  main:
    api: messages
    base_url: https://models.example.com
    credential_env: PANEL_MODEL_KEY
    cache_lifetime: 1h
    max_output_tokens: 64000
model:
  name: some-model
  provider: main
  prices: {fresh: 3, stored: 3.75, reused: 0.3, output: 15}
  effort: medium
budget:
  token_cap: 400000
  time_limit: 25m
transcripts:
  directory: /var/lib/panel/transcripts
rules:
  lenses: {off: [intent_and_scope], released: [tests]}
  never_skip:
    - {paths: ["billing/**"], lenses: [correctness]}
  guidance: Flag any new dependency.
  request_changes: {enabled: true, tunable: false}
repositories:
  acme/shop:
    acting: on
  acme/docs:
    acting: repository
  acme/tools:
guests:
  acting: repository
trailer: powered by [GraphN](https://graphn.ai)
surfaces:
  github:
    command: [/opt/panel/bin/panel-github, --config, /etc/panel/github.yaml]
    environment: [GITHUB_APP_KEY, HTTPS_PROXY]
    timeout: 60s
`

const (
	oneProvider = "providers: {main: {api: messages, credential_env: KEY}}\n"
	itsModel    = "model: {name: m, provider: main}\n"
	aBudget     = "budget: {token_cap: 1}\n"
)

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

	yes, no := true, false

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Equal(t, Model{Name: "some-model", Provider: "main", Prices: &Prices{Fresh: 3, Stored: 3.75, Reused: 0.3, Output: 15, Currency: "$"}, Effort: "medium"}, loaded.Model)
	assert.Equal(t, 400000, loaded.Budget.TokenCap)
	assert.Equal(t, 25*time.Minute, loaded.Budget.TimeLimit)
	assert.Equal(t, &Transcripts{Directory: "/var/lib/panel/transcripts"}, loaded.Transcripts)
	provider := loaded.Providers["main"]
	assert.Equal(t, APIMessages, provider.API)
	assert.Equal(t, "https://models.example.com", provider.BaseURL)
	assert.Equal(t, "s3cret", provider.Credential.Reveal())
	assert.Equal(t, time.Hour, provider.CacheLifetime)
	assert.Equal(t, 64_000, provider.MaxOutputTokens)
	assert.Equal(t, "powered by [GraphN](https://graphn.ai)", loaded.Trailer)
	assert.Equal(t, rules.Operator{
		Lenses:         rules.OperatorLenses{Off: []review.Lens{review.LensIntentAndScope}, Released: []review.Lens{review.LensTests}},
		NeverSkip:      []rules.NeverSkip{{Paths: []string{"billing/**"}, Lenses: []review.Lens{review.LensCorrectness}}},
		Guidance:       "Flag any new dependency.",
		RequestChanges: rules.RequestChanges{Enabled: &yes, Tunable: &no},
	}, loaded.Rules)
	assert.Equal(t, map[string]Repository{"acme/shop": {Acting: rules.ActingOn}, "acme/docs": {Acting: rules.ActingRepository}, "acme/tools": {}},
		loaded.Configured)
	assert.Equal(t, Repository{Acting: rules.ActingRepository}, loaded.Guests)
	assert.Equal(t, map[SurfaceName]Surface{"github": {
		Command:     []string{"/opt/panel/bin/panel-github", "--config", "/etc/panel/github.yaml"},
		Environment: []string{"GITHUB_APP_KEY", "HTTPS_PROXY"},
		Timeout:     time.Minute,
	}}, loaded.Surfaces)
}

func TestLoad_TheBaseURLIsOptional(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(oneProvider+itsModel+aBudget), nil)
	source.EXPECT().LookupEnv("KEY").Return("s3cret", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Empty(t, loaded.Providers["main"].BaseURL)
	assert.Equal(t, 5*time.Minute, loaded.Providers["main"].CacheLifetime, "most endpoints keep a store 5 minutes")
	assert.Equal(t, DefaultMaxOutputTokens, loaded.Providers["main"].MaxOutputTokens, "left out, a reply may hold as much as the API allows")
	assert.Nil(t, loaded.Transcripts, "transcripts are off unless the operator turns them on")
	assert.Equal(t, rules.Operator{}, loaded.Rules, "without rules, every lens is mandatory and none is held to any path")
}

func TestLoad_TheResponsesAPIKeepsAStoreForThirtyMinutesUnlessTheOperatorSaysOtherwise(t *testing.T) {
	for lifetime, want := range map[string]time.Duration{"": 30 * time.Minute, ", cache_lifetime: 5m": 5 * time.Minute} {
		source := NewMockSource(t)
		file := "providers: {main: {api: responses, credential_env: KEY" + lifetime + "}}\n" + itsModel + aBudget
		source.EXPECT().ReadFile("panel.yaml").Return([]byte(file), nil)
		source.EXPECT().LookupEnv("KEY").Return("s3cret", true)

		loaded, err := Load("panel.yaml", source)

		require.NoError(t, err)
		assert.Equal(t, APIResponses, loaded.Providers["main"].API)
		assert.Equal(t, want, loaded.Providers["main"].CacheLifetime)
		assert.Equal(t, DefaultMaxOutputTokens, loaded.Providers["main"].MaxOutputTokens)
	}
}

func TestLoad_PricesAreInDollarsUnlessTheOperatorSaysOtherwise(t *testing.T) {
	for currency, want := range map[string]string{"": "$", "\n    currency: EUR": "EUR"} {
		source := NewMockSource(t)
		file := oneProvider + "model:\n  name: m\n  provider: main\n  prices:\n    fresh: 1" + currency + "\n" + aBudget
		source.EXPECT().ReadFile("panel.yaml").Return([]byte(file), nil)
		source.EXPECT().LookupEnv("KEY").Return("s3cret", true)

		loaded, err := Load("panel.yaml", source)

		require.NoError(t, err)
		assert.Equal(t, want, loaded.Model.Prices.Currency)
	}
}

func TestLoad_ACompanionHoldsItsOwnCredential(t *testing.T) {
	source := NewMockSource(t)
	file := "providers: {main: {companion: codex}, spare: {api: messages, credential_env: KEY}}\n" + itsModel + aBudget
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(file), nil)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Equal(t, Provider{Companion: CompanionCodex}, loaded.Providers[loaded.Model.Provider])
}

func TestLoad_OnlyTheSelectedCompanionRulesOutTranscripts(t *testing.T) {
	source := NewMockSource(t)
	file := "providers: {main: {api: messages, credential_env: KEY}, spare: {companion: codex}}\n" +
		itsModel + aBudget + "transcripts: {directory: records}\n"
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(file), nil)
	source.EXPECT().LookupEnv("KEY").Return("s3cret", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Equal(t, &Transcripts{Directory: "records"}, loaded.Transcripts)
}

func TestLoad_OnlyTheProviderTheModelRunsOnNeedsItsCredential(t *testing.T) {
	source := NewMockSource(t)
	file := "providers:\n  main: {api: messages, credential_env: KEY}\n  spare: {api: messages, credential_env: SPARE_KEY}\n" + itsModel + aBudget
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(file), nil)
	source.EXPECT().LookupEnv("KEY").Return("s3cret", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Equal(t, "s3cret", loaded.Providers["main"].Credential.Reveal())
	assert.Empty(t, loaded.Providers["spare"].Credential.Reveal())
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
		"not YAML":                                 {"model: [", "panel.yaml"},
		"an empty file":                            {"", "empty"},
		"a second document":                        {oneProvider + itsModel + aBudget + "---\n" + aBudget, "more than one document"},
		"an unknown setting":                       {oneProvider + "model: {name: m, provider: main, colour: blue}\n" + aBudget, "colour"},
		"a negative time limit":                    {oneProvider + itsModel + "budget: {token_cap: 1, time_limit: -1m}\n", "budget.time_limit cannot be negative"},
		"a trailer of two lines":                   {oneProvider + itsModel + aBudget + "trailer: \"one\\ntwo\"\n", "trailer is one line"},
		"a trailer too long":                       {oneProvider + itsModel + aBudget + "trailer: " + strings.Repeat("x", 201) + "\n", "trailer is one line of at most 200 characters"},
		"a cache lifetime too short to keep alive": {"providers:\n  main: {api: messages, credential_env: KEY, cache_lifetime: 1m}\n" + itsModel + aBudget, "providers.main.cache_lifetime must be longer than 1m0s"},
		"a negative output ceiling":                {"providers:\n  main: {api: messages, credential_env: KEY, max_output_tokens: -1}\n" + itsModel + aBudget, "providers.main.max_output_tokens cannot be negative"},
		"a time limit not a duration":              {oneProvider + itsModel + "budget: {token_cap: 1, time_limit: soon}\n", "cannot unmarshal !!str `soon` into time.Duration"},
		"no providers":                             {itsModel + aBudget, "providers"},
		"an unknown companion": {
			"providers: {main: {companion: other}}\n" + itsModel + aBudget, "providers.main.companion",
		},
		"transcripts with a selected companion": {
			"providers: {main: {companion: codex}}\n" + itsModel + aBudget + "transcripts: {directory: records}\n",
			`the "codex" companion does not support transcripts`,
		},
		"a companion and an api": {
			"providers: {main: {companion: codex, api: messages}}\n" + itsModel + aBudget, "companion cannot be combined",
		},
		"a credential for a companion": {
			"providers: {main: {companion: codex, credential_env: KEY}}\n" + itsModel + aBudget, "companion cannot be combined",
		},
		"a command for a companion": {
			"providers: {main: {companion: codex, command: /bin/a}}\n" + itsModel + aBudget, "command",
		},
		"a provider with no api": {
			"providers: {main: {credential_env: KEY}}\n" + itsModel + aBudget, "providers.main.api is required",
		},
		"an api Panel does not speak": {
			"providers: {main: {api: telepathy, credential_env: KEY}}\n" + itsModel + aBudget, `providers.main.api "telepathy"`,
		},
		"a provider with no credential source": {
			"providers: {main: {api: messages}}\n" + itsModel + aBudget, "providers.main.credential_env",
		},
		"a relative base URL": {
			"providers: {main: {api: messages, credential_env: KEY, base_url: models/v1}}\n" + itsModel + aBudget, "providers.main.base_url",
		},
		"a base URL carrying a password": {
			"providers: {main: {api: messages, credential_env: KEY, base_url: \"https://user:hunter2@models.example.com\"}}\n" + itsModel + aBudget,
			"user name or password",
		},
		"no model name":     {oneProvider + "model: {provider: main}\n" + aBudget, "model.name"},
		"no model provider": {oneProvider + "model: {name: m}\n" + aBudget, "model.provider is required"},
		"a model on a provider nobody declared": {
			oneProvider + "model: {name: m, provider: elsewhere}\n" + aBudget, `"elsewhere"`,
		},
		"a negative price":               {oneProvider + "model: {name: m, provider: main, prices: {output: -1}}\n" + aBudget, "model.prices cannot be negative"},
		"an effort it does not know":     {oneProvider + "model: {name: m, provider: main, effort: lots}\n" + aBudget, `model.effort is low, medium or high, not "lots"`},
		"no budget cap":                  {oneProvider + itsModel, "budget.token_cap"},
		"transcripts with nowhere to go": {oneProvider + itsModel + aBudget + "transcripts: {directory: \" \"}\n", "transcripts.directory is required"},
		"a negative cap":                 {oneProvider + itsModel + "budget: {token_cap: -5}\n", "budget.token_cap"},
		"rules that turn every lens off": {
			oneProvider + itsModel + aBudget + "rules: {lenses: {off: [correctness, security, intent_and_scope, tests]}}\n", "rules.lenses.off turns off every lens",
		},
		"rules that never skip a lens they turn off": {
			oneProvider + itsModel + aBudget + "rules: {lenses: {off: [tests]}, never_skip: [{paths: [a/**], lenses: [tests]}]}\n",
			"rules.never_skip[0] names tests, which lenses.off turns off",
		},
		"an unknown rule": {oneProvider + itsModel + aBudget + "rules: {cross_check: false}\n", "cross_check"},
		"requesting changes switched by a word": {
			oneProvider + itsModel + aBudget + "rules: {request_changes: {enabled: sometimes}}\n", "cannot unmarshal",
		},
		"an unknown request_changes setting": {
			oneProvider + itsModel + aBudget + "rules: {request_changes: {mandatory: true}}\n", "mandatory",
		},
		"a repository acting in a way Panel does not know": {
			oneProvider + itsModel + aBudget + "repositories: {acme/shop: {acting: both}}\n", `repositories.acme/shop.acting is off, on or repository, not "both"`,
		},
		"a repository acting written as true or false": {
			oneProvider + itsModel + aBudget + "repositories: {acme/shop: {acting: true}}\n", `repositories.acme/shop.acting is off, on or repository, not "true"`,
		},
		"a repository with no name": {
			oneProvider + itsModel + aBudget + "repositories: {\"\": {acting: on}}\n", "repositories: a repository's name cannot be empty",
		},
		"a repository's name holding a space": {
			oneProvider + itsModel + aBudget + "repositories: {\" acme/shop \": {acting: on}}\n", "holds a space",
		},
		"a repository named twice in different cases": {
			oneProvider + itsModel + aBudget + "repositories: {acme/shop: {acting: off}, Acme/Shop: {acting: on}}\n",
			`repositories: "Acme/Shop" and "acme/shop" name one repository`,
		},
		"an unknown repository setting": {
			oneProvider + itsModel + aBudget + "repositories: {acme/shop: {approval: {enabled_by: both}}}\n", "approval",
		},
		"guests acting in a way Panel does not know": {
			oneProvider + itsModel + aBudget + "guests: {acting: sometimes}\n", `guests.acting is off, on or repository, not "sometimes"`,
		},
		"guests requesting changes on their own": {
			oneProvider + itsModel + aBudget + "guests: {request_changes: true}\n", "request_changes",
		},
		"a surface with no command": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {timeout: 1m}}\n", "surfaces.github.command is required",
		},
		"a surface whose program would be looked up": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [panel-github], timeout: 1m}}\n",
			`surfaces.github.command starts with "panel-github", which is not an absolute path`,
		},
		"a surface run through a relative path": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [./bin/panel-github], timeout: 1m}}\n", "not an absolute path",
		},
		"a surface with no timeout": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [/bin/a]}}\n", "surfaces.github.timeout is required",
		},
		"a surface timeout past the bound": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [/bin/a], timeout: 11m}}\n", "at most 10m0s",
		},
		"a surface passed a variable that is no name": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [/bin/a], timeout: 1m, environment: [\"A=B\"]}}\n",
			`surfaces.github.environment lists "A=B", which is not a variable's name`,
		},
		"a surface passed a variable twice": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [/bin/a], timeout: 1m, environment: [A, A]}}\n", "lists A twice",
		},
		"a surface passed the model's credential": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [/bin/a], timeout: 1m, environment: [KEY]}}\n",
			"surfaces.github.environment lists KEY, which holds a model provider's credential",
		},
		"a surface no front end could name": {
			oneProvider + itsModel + aBudget + "surfaces: {\"git hub\": {command: [/bin/a], timeout: 1m}}\n", `"git hub" is not a name a front end can pick`,
		},
		"an unknown surface setting": {
			oneProvider + itsModel + aBudget + "surfaces: {github: {command: [/bin/a], timeout: 1m, shell: true}}\n", "shell",
		},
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

func TestLoad_ABaseURLItRejectsIsNotEchoed(t *testing.T) {
	source := NewMockSource(t)
	file := "providers: {main: {api: messages, credential_env: KEY, base_url: \"https://user:hunter2@models.example.com\"}}\n" + itsModel + aBudget
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(file), nil)

	_, err := Load("panel.yaml", source)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestLoad_ACredentialThatIsNotSetIsAnError(t *testing.T) {
	for name, value := range map[string]struct {
		text  string
		found bool
	}{
		"unset":         {"", false},
		"set but empty": {"", true},
		"only space":    {" \n", true},
	} {
		t.Run(name, func(t *testing.T) {
			source := NewMockSource(t)
			source.EXPECT().ReadFile("panel.yaml").Return([]byte(complete), nil)
			source.EXPECT().LookupEnv("PANEL_MODEL_KEY").Return(value.text, value.found)

			_, err := Load("panel.yaml", source)

			assert.ErrorContains(t, err, "PANEL_MODEL_KEY")
		})
	}
}

func TestLoad_ACredentialIsTakenWithoutItsSurroundingSpace(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(complete), nil)
	source.EXPECT().LookupEnv("PANEL_MODEL_KEY").Return("  s3cret\n", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	assert.Equal(t, "s3cret", loaded.Providers["main"].Credential.Reveal())
}

func TestSecret_NeverPrintsItself(t *testing.T) {
	loaded := Settings{Providers: map[string]Provider{"main": {API: APIMessages, Credential: Secret("s3cret")}}}

	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		assert.NotContains(t, fmt.Sprintf(format, loaded), "s3cret", format)
		assert.NotContains(t, fmt.Sprintf(format, loaded.Providers["main"].Credential), "s3cret", format)
	}
}

func TestSecret_NeverEncodesItself(t *testing.T) {
	loaded := Settings{Providers: map[string]Provider{"main": {API: APIMessages, Credential: Secret("s3cret")}}}

	asJSON, err := json.Marshal(loaded)
	require.NoError(t, err)
	assert.NotContains(t, string(asJSON), "s3cret")

	aloneAsJSON, err := json.Marshal(map[string]Secret{"key": loaded.Providers["main"].Credential})
	require.NoError(t, err)
	assert.JSONEq(t, `{"key":"[redacted]"}`, string(aloneAsJSON))

	asYAML, err := yaml.Marshal(map[string]Secret{"key": loaded.Providers["main"].Credential})
	require.NoError(t, err)
	assert.NotContains(t, string(asYAML), "s3cret")
}

func TestRepositories_ARepositoryNotNamedIsAGuestAndNothingActsByDefault(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(oneProvider+itsModel+aBudget+
		"repositories:\n  acme/shop: {acting: on}\n  acme/docs: {acting: repository}\n  acme/tools: {}\n  acme/site:\n"), nil)
	source.EXPECT().LookupEnv("KEY").Return("k", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	for repository, want := range map[string]rules.Enablement{
		"acme/shop":    {Acting: rules.ActingOn},
		"acme/docs":    {Acting: rules.ActingRepository},
		"acme/tools":   {Acting: rules.ActingOff},
		"acme/site":    {Acting: rules.ActingOff},
		"someone/else": {Acting: rules.ActingOff, Guest: true},
		"Acme/Shop":    {Acting: rules.ActingOn},
	} {
		assert.Equal(t, want, loaded.Enablement(repository), repository)
	}
}

func TestRepositories_ANameInAnotherCaseNeverTakesTheGuestsSetting(t *testing.T) {
	source := NewMockSource(t)
	source.EXPECT().ReadFile("panel.yaml").Return([]byte(oneProvider+itsModel+aBudget+
		"repositories: {Acme/Shop: {acting: off}}\nguests: {acting: on}\n"), nil)
	source.EXPECT().LookupEnv("KEY").Return("k", true)

	loaded, err := Load("panel.yaml", source)

	require.NoError(t, err)
	for _, repository := range []string{"Acme/Shop", "acme/shop", "ACME/SHOP"} {
		assert.Equal(t, rules.Enablement{Acting: rules.ActingOff}, loaded.Enablement(repository), repository)
	}
}

func TestRepositories_AGuestTakesTheGuestsSetting(t *testing.T) {
	for acting, want := range map[string]rules.Acting{"off": rules.ActingOff, "on": rules.ActingOn, "repository": rules.ActingRepository} {
		source := NewMockSource(t)
		source.EXPECT().ReadFile("panel.yaml").Return([]byte(oneProvider+itsModel+aBudget+"guests: {acting: "+acting+"}\n"), nil)
		source.EXPECT().LookupEnv("KEY").Return("k", true)

		loaded, err := Load("panel.yaml", source)

		require.NoError(t, err)
		assert.Equal(t, rules.Enablement{Acting: want, Guest: true}, loaded.Enablement("acme/shop"), acting)
	}
}

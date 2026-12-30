package settings

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/one-harsh/panel/internal/rules"
)

const PathEnv = "PANEL_SETTINGS"

type Source interface {
	ReadFile(path string) ([]byte, error)
	LookupEnv(name string) (string, bool)
}

type OS struct{}

func (OS) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (OS) LookupEnv(name string) (string, bool) { return os.LookupEnv(name) }

type Secret string

const redacted = "[redacted]"

// Printing or logging the settings can never carry a credential out.
func (Secret) String() string   { return redacted }
func (Secret) GoString() string { return redacted }

func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

func (s Secret) Reveal() string { return string(s) }

// Each names a wire protocol, not a vendor: any endpoint that speaks it is
// reached the same way.
const (
	APIMessages  = "messages"
	APIResponses = "responses"
)

const CompanionCodex = "codex"

type Provider struct {
	Companion string `yaml:"companion"`
	API       string `yaml:"api"`
	BaseURL   string `yaml:"base_url"`
	// The credential is never written in the settings file, only where to find it.
	CredentialEnv string        `yaml:"credential_env"`
	Credential    Secret        `yaml:"-" json:"-"`
	CacheLifetime time.Duration `yaml:"cache_lifetime"`
	// The most one reply may hold, reasoning included.
	MaxOutputTokens int `yaml:"max_output_tokens"`
}

const DefaultCacheLifetime = 5 * time.Minute

// The responses API keeps a store at least this long for its plain price.
const ResponsesCacheLifetime = 30 * time.Minute

// What the messages and responses APIs allow one reply; another API may bring
// its own.
const DefaultMaxOutputTokens = 128_000

const KeepAliveMargin = time.Minute

type Model struct {
	Name     string `yaml:"name"`
	Provider string `yaml:"provider"`
	// Without prices a review still runs, and its artifact says its costs are
	// unknown rather than zero.
	Prices *Prices `yaml:"prices"`
	// Optional: left out, the model reasons as long as its provider sets by
	// default, which a model given to long reasoning can spend a persona's
	// whole budget on.
	Effort string `yaml:"effort"`
}

// Per million tokens, in whatever currency the operator pays in.
type Prices struct {
	Fresh    float64 `yaml:"fresh"`
	Stored   float64 `yaml:"stored"`
	Reused   float64 `yaml:"reused"`
	Output   float64 `yaml:"output"`
	Currency string  `yaml:"currency"`
}

const DefaultCurrency = "$"

type Budget struct {
	TokenCap int `yaml:"token_cap"`
	// Zero for no limit, so a review run by hand is not cut short.
	TimeLimit time.Duration `yaml:"time_limit"`
}

// A transcript holds the code under review, so only the operator turns it on
// and chooses where it is kept.
type Transcripts struct {
	Directory string `yaml:"directory"`
}

type SurfaceName string

func (n SurfaceName) valid() bool {
	return surfaceName.MatchString(string(n))
}

// Whoever writes the settings chooses which program runs with a credential in
// reach, so an adapter is named here and never by a repository.
type Surface struct {
	// Run directly, never through a shell, and never looked up on a search
	// path, which would come from Panel's environment.
	Command []string `yaml:"command"`
	// The adapter gets these variables and nothing else of Panel's
	// environment, so the model's credential never reaches it.
	Environment []string      `yaml:"environment"`
	Timeout     time.Duration `yaml:"timeout"`
	// On unless turned off, so absent differs from false.
	Acknowledge *bool `yaml:"acknowledge"`
}

func (s Surface) Acknowledges() bool { return s.Acknowledge == nil || *s.Acknowledge }

// TODO: the longest a call to an adapter may take is a first guess.
const maxSurfaceTimeout = 10 * time.Minute

type Repository struct {
	Acting rules.Acting `yaml:"acting"`
}

// A repository is named as its front end names the change's repository, and
// one not named is a guest. Case does not tell two apart, as it does not on a
// code host: a repository spelled another way would otherwise be a guest, which
// may be allowed more than the operator gave it.
type Repositories struct {
	Configured map[string]Repository `yaml:"repositories"`
	Guests     Repository            `yaml:"guests"`
}

func (r Repositories) Enablement(repository string) rules.Enablement {
	configured, named := r.Guests, false
	for name, given := range r.Configured {
		if strings.EqualFold(name, repository) {
			configured, named = given, true
		}
	}
	return rules.Enablement{Acting: cmp.Or(configured.Acting, rules.ActingOff), Guest: !named}
}

type Settings struct {
	Providers    map[string]Provider `yaml:"providers"`
	Model        Model               `yaml:"model"`
	Budget       Budget              `yaml:"budget"`
	Transcripts  *Transcripts        `yaml:"transcripts"`
	Rules        rules.Operator      `yaml:"rules"`
	Repositories `yaml:",inline"`
	Trailer      string                  `yaml:"trailer"`
	Surfaces     map[SurfaceName]Surface `yaml:"surfaces"`
}

const maxTrailerRunes = 200

func Locate(given string, source Source) (string, error) {
	if given != "" {
		return given, nil
	}
	if path, ok := source.LookupEnv(PathEnv); ok && path != "" {
		return path, nil
	}
	return "", fmt.Errorf("no settings file: pass its path or set %s", PathEnv)
}

func Load(path string, source Source) (Settings, error) {
	data, err := source.ReadFile(path)
	if err != nil {
		return Settings{}, fmt.Errorf("settings %s: %w", path, err)
	}

	var loaded Settings
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&loaded); err != nil {
		if errors.Is(err, io.EOF) {
			return Settings{}, fmt.Errorf("settings %s: the file is empty", path)
		}
		return Settings{}, fmt.Errorf("settings %s: %w", path, err)
	}
	// A second document would be ignored without a word, and a reader of the
	// file would believe its settings applied.
	if err := decoder.Decode(&Settings{}); !errors.Is(err, io.EOF) {
		return Settings{}, fmt.Errorf("settings %s: the file holds more than one document", path)
	}

	// A missing or malformed setting fails here, so nothing downstream guards
	// against a setting that was never given. Three have defaults: a
	// provider's cache lifetime, as long as its API keeps a store, its output
	// ceiling, the most its API allows, and the currency prices are in.
	if err := check(loaded); err != nil {
		return Settings{}, fmt.Errorf("settings %s: %w", path, err)
	}
	if prices := loaded.Model.Prices; prices != nil && prices.Currency == "" {
		prices.Currency = DefaultCurrency
	}
	for name, provider := range loaded.Providers {
		if provider.Companion != "" {
			continue
		}
		if provider.CacheLifetime == 0 && provider.API == APIResponses {
			provider.CacheLifetime = ResponsesCacheLifetime
		}
		if provider.CacheLifetime == 0 {
			provider.CacheLifetime = DefaultCacheLifetime
		}
		if provider.MaxOutputTokens == 0 {
			provider.MaxOutputTokens = DefaultMaxOutputTokens
		}
		loaded.Providers[name] = provider
	}

	// Only the provider the model runs on has to be reachable: a provider
	// declared for later is not a reason to fail today.
	provider := loaded.Providers[loaded.Model.Provider]
	if provider.Companion != "" {
		return loaded, nil
	}
	credential, ok := source.LookupEnv(provider.CredentialEnv)
	// A credential pasted with its line ending would be sent with it.
	credential = strings.TrimSpace(credential)
	if !ok || credential == "" {
		return Settings{}, fmt.Errorf("settings %s: environment variable %s holds no credential", path, provider.CredentialEnv)
	}
	provider.Credential = Secret(credential)
	loaded.Providers[loaded.Model.Provider] = provider

	return loaded, nil
}

func check(loaded Settings) error {
	if len(loaded.Providers) == 0 {
		return errors.New("providers: at least one is required")
	}
	for name, provider := range loaded.Providers {
		if err := checkProvider(provider); err != nil {
			return fmt.Errorf("providers.%s.%w", name, err)
		}
	}
	if loaded.Model.Name == "" {
		return errors.New("model.name is required")
	}
	if loaded.Model.Provider == "" {
		return errors.New("model.provider is required")
	}
	if _, declared := loaded.Providers[loaded.Model.Provider]; !declared {
		return fmt.Errorf("model.provider names %q, which providers does not declare", loaded.Model.Provider)
	}
	if prices := loaded.Model.Prices; prices != nil && (prices.Fresh < 0 || prices.Stored < 0 || prices.Reused < 0 || prices.Output < 0) {
		return errors.New("model.prices cannot be negative")
	}
	if strings.ContainsAny(loaded.Trailer, "\r\n") || utf8.RuneCountInString(loaded.Trailer) > maxTrailerRunes {
		return fmt.Errorf("trailer is one line of at most %d characters", maxTrailerRunes)
	}
	switch loaded.Model.Effort {
	case "", "low", "medium", "high":
	default:
		return fmt.Errorf("model.effort is low, medium or high, not %q", loaded.Model.Effort)
	}
	if loaded.Transcripts != nil && strings.TrimSpace(loaded.Transcripts.Directory) == "" {
		return errors.New("transcripts.directory is required when transcripts are on")
	}
	// TODO: Lift this restriction when companions can record transcripts.
	if companion := loaded.Providers[loaded.Model.Provider].Companion; companion != "" && loaded.Transcripts != nil {
		return fmt.Errorf("the %q companion does not support transcripts", companion)
	}
	if loaded.Budget.TokenCap <= 0 {
		return errors.New("budget.token_cap must be greater than zero")
	}
	if loaded.Budget.TimeLimit < 0 {
		return errors.New("budget.time_limit cannot be negative")
	}
	if err := loaded.Rules.Check(); err != nil {
		return fmt.Errorf("rules.%w", err)
	}
	for name, repository := range loaded.Configured {
		if strings.TrimSpace(name) == "" {
			return errors.New("repositories: a repository's name cannot be empty")
		}
		// A name the front end gives never holds a space, so one that does
		// would silently never match and leave the repository a guest.
		if strings.ContainsFunc(name, unicode.IsSpace) {
			return fmt.Errorf("repositories: %q holds a space, which no repository's name does", name)
		}
		for other := range loaded.Configured {
			if other != name && strings.EqualFold(other, name) {
				return fmt.Errorf("repositories: %q and %q name one repository, as case does not tell two apart; keep one", min(name, other), max(name, other))
			}
		}
		if err := rules.CheckActing("acting", repository.Acting); err != nil {
			return fmt.Errorf("repositories.%s.%w", name, err)
		}
	}
	if err := rules.CheckActing("acting", loaded.Guests.Acting); err != nil {
		return fmt.Errorf("guests.%w", err)
	}
	credentials := map[string]bool{}
	for _, provider := range loaded.Providers {
		if provider.CredentialEnv != "" {
			credentials[provider.CredentialEnv] = true
		}
	}
	for name, surface := range loaded.Surfaces {
		if !name.valid() {
			return fmt.Errorf("surfaces: %q is not a name a front end can pick; use letters, digits, '.', '_' and '-'", name)
		}
		if err := checkSurface(surface, credentials); err != nil {
			return fmt.Errorf("surfaces.%s.%w", name, err)
		}
	}
	return nil
}

var (
	surfaceName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func checkSurface(surface Surface, credentials map[string]bool) error {
	if len(surface.Command) == 0 || surface.Command[0] == "" {
		return errors.New("command is required: the adapter's program, by absolute path, and its arguments")
	}
	if !filepath.IsAbs(surface.Command[0]) {
		return fmt.Errorf("command starts with %q, which is not an absolute path: the program is run directly and never looked up", surface.Command[0])
	}
	seen := map[string]bool{}
	for _, name := range surface.Environment {
		switch {
		case !variableName.MatchString(name):
			return fmt.Errorf("environment lists %q, which is not a variable's name", name)
		case seen[name]:
			return fmt.Errorf("environment lists %s twice", name)
		case credentials[name]:
			return fmt.Errorf("environment lists %s, which holds a model provider's credential; an adapter never gets it", name)
		}
		seen[name] = true
	}
	if surface.Timeout <= 0 || surface.Timeout > maxSurfaceTimeout {
		return fmt.Errorf("timeout is required, longer than zero and at most %s: it bounds each call to the adapter", maxSurfaceTimeout)
	}
	return nil
}

func checkProvider(provider Provider) error {
	if provider.Companion != "" {
		if provider.Companion != CompanionCodex {
			return fmt.Errorf("companion %q is not one Panel supports", provider.Companion)
		}
		if provider.API != "" || provider.BaseURL != "" || provider.CredentialEnv != "" ||
			provider.CacheLifetime != 0 || provider.MaxOutputTokens != 0 {
			return errors.New("companion cannot be combined with api, base_url, credential_env, cache_lifetime or max_output_tokens")
		}
		return nil
	}
	switch provider.API {
	case APIMessages, APIResponses:
	case "":
		return errors.New("api is required unless a companion is named")
	default:
		return fmt.Errorf("api %q is not one Panel speaks", provider.API)
	}
	if provider.CredentialEnv == "" {
		return errors.New("credential_env is required")
	}
	if provider.CacheLifetime != 0 && provider.CacheLifetime <= KeepAliveMargin {
		return fmt.Errorf("cache_lifetime must be longer than %s: a waiting persona refreshes what was stored for it %s before it expires", KeepAliveMargin, KeepAliveMargin)
	}
	if provider.MaxOutputTokens < 0 {
		return errors.New("max_output_tokens cannot be negative")
	}
	if provider.BaseURL != "" {
		base, err := url.Parse(provider.BaseURL)
		// The value is kept out of both messages: it may be the very thing
		// that must not be shown.
		if err != nil || base.Scheme == "" || base.Host == "" {
			return errors.New("base_url is not an absolute URL")
		}
		if base.User != nil {
			return errors.New("base_url must not carry a user name or password: the credential is never written in the settings file")
		}
	}
	return nil
}

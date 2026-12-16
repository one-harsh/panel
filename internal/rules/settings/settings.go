package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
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

// APIMessages names a wire protocol, not a vendor: any endpoint that speaks
// it is reached the same way.
const APIMessages = "messages"

type Provider struct {
	API     string `yaml:"api"`
	BaseURL string `yaml:"base_url"`
	// The credential is never written in the settings file, only where to find it.
	CredentialEnv string        `yaml:"credential_env"`
	Credential    Secret        `yaml:"-" json:"-"`
	CacheLifetime time.Duration `yaml:"cache_lifetime"`
}

const DefaultCacheLifetime = 5 * time.Minute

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

type Settings struct {
	Providers   map[string]Provider `yaml:"providers"`
	Model       Model               `yaml:"model"`
	Budget      Budget              `yaml:"budget"`
	Transcripts *Transcripts        `yaml:"transcripts"`
	Rules       rules.Operator      `yaml:"rules"`
	Trailer     string              `yaml:"trailer"`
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
	// against a setting that was never given. Two have defaults: a provider's
	// cache lifetime, as most endpoints keep a store 5 minutes, and the
	// currency prices are in.
	if err := check(loaded); err != nil {
		return Settings{}, fmt.Errorf("settings %s: %w", path, err)
	}
	if prices := loaded.Model.Prices; prices != nil && prices.Currency == "" {
		prices.Currency = DefaultCurrency
	}
	for name, provider := range loaded.Providers {
		if provider.CacheLifetime == 0 {
			provider.CacheLifetime = DefaultCacheLifetime
			loaded.Providers[name] = provider
		}
	}

	// Only the provider the model runs on has to be reachable: a provider
	// declared for later is not a reason to fail today.
	provider := loaded.Providers[loaded.Model.Provider]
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
	if prices := loaded.Model.Prices; prices != nil && !isCurrency(prices.Currency) {
		return errors.New("model.prices.currency is a code of up to 5 letters, such as EUR, or a symbol with no letters, such as €")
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
	if loaded.Budget.TokenCap <= 0 {
		return errors.New("budget.token_cap must be greater than zero")
	}
	if loaded.Budget.TimeLimit < 0 {
		return errors.New("budget.time_limit cannot be negative")
	}
	if err := loaded.Rules.Check(); err != nil {
		return fmt.Errorf("rules.%w", err)
	}
	return nil
}

func checkProvider(provider Provider) error {
	switch provider.API {
	case APIMessages:
	case "":
		return errors.New("api is required")
	default:
		return fmt.Errorf("api %q is not one Panel speaks", provider.API)
	}
	if provider.CredentialEnv == "" {
		return errors.New("credential_env is required")
	}
	if provider.CacheLifetime != 0 && provider.CacheLifetime <= KeepAliveMargin {
		return fmt.Errorf("cache_lifetime must be longer than %s: a waiting persona refreshes what was stored for it %s before it expires", KeepAliveMargin, KeepAliveMargin)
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

// The currency reaches every published review, so it is a plain code or
// symbol and nothing that could become the review's own structure.
func isCurrency(currency string) bool {
	if currency == "" {
		return true
	}
	letters := 0
	for _, r := range currency {
		if unicode.IsSpace(r) || r == '|' || r == '*' || r == '_' || r == '`' || r == '<' {
			return false
		}
		if unicode.IsLetter(r) {
			letters++
		}
	}
	count := utf8.RuneCountInString(currency)
	return count <= 5 && (letters == 0 || letters == count)
}

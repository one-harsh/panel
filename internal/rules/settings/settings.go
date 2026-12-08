package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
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

type Model struct {
	Name     string `yaml:"name"`
	Endpoint string `yaml:"endpoint"`
	// The credential is never written in the settings file, only where to find it.
	CredentialEnv string `yaml:"credential_env"`
	Credential    Secret `yaml:"-" json:"-"`
}

type Budget struct {
	TokenCap int `yaml:"token_cap"`
}

type Settings struct {
	Model  Model  `yaml:"model"`
	Budget Budget `yaml:"budget"`
}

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

	// There are no defaults: a missing or malformed setting fails here, so
	// nothing downstream guards against a setting that was never given.
	if err := check(loaded); err != nil {
		return Settings{}, fmt.Errorf("settings %s: %w", path, err)
	}

	credential, ok := source.LookupEnv(loaded.Model.CredentialEnv)
	// A credential pasted with its line ending would be sent with it.
	credential = strings.TrimSpace(credential)
	if !ok || credential == "" {
		return Settings{}, fmt.Errorf("settings %s: environment variable %s holds no credential", path, loaded.Model.CredentialEnv)
	}
	loaded.Model.Credential = Secret(credential)

	return loaded, nil
}

func check(loaded Settings) error {
	if loaded.Model.Name == "" {
		return errors.New("model.name is required")
	}
	if loaded.Model.CredentialEnv == "" {
		return errors.New("model.credential_env is required")
	}
	if loaded.Model.Endpoint != "" {
		endpoint, err := url.Parse(loaded.Model.Endpoint)
		// The value is kept out of both messages: it may be the very thing
		// that must not be shown.
		if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
			return errors.New("model.endpoint is not an absolute URL")
		}
		if endpoint.User != nil {
			return errors.New("model.endpoint must not carry a user name or password: the credential is never written in the settings file")
		}
	}
	if loaded.Budget.TokenCap <= 0 {
		return errors.New("budget.token_cap must be greater than zero")
	}
	return nil
}

package github

import (
	"crypto/rsa"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/transport"
)

type Options struct {
	// GitHub's own, or a GitHub Enterprise Server's, such as
	// https://github.example.com/api/v3.
	API   string
	AppID int64
	Key   *rsa.PrivateKey
}

type Client struct {
	api  *url.URL
	http *http.Client
	auth *appAuth

	owner, name  string
	bot          int64
	installation int64
}

func ParseAPI(text string) (*url.URL, error) {
	api, err := url.Parse(strings.TrimSuffix(text, "/"))
	if err != nil {
		return nil, fmt.Errorf("the API URL: %w", err)
	}
	// The installation token rides on every request, so it never crosses in
	// the clear.
	if api.Scheme != "https" || api.Host == "" {
		return nil, fmt.Errorf("the API URL %q is not an https URL", text)
	}
	return api, nil
}

func New(base http.RoundTripper, log io.Writer, options Options) (*Client, error) {
	api, err := ParseAPI(options.API)
	if err != nil {
		return nil, err
	}
	if options.AppID <= 0 {
		return nil, fmt.Errorf("the App id %d is not a GitHub App's", options.AppID)
	}
	auth := &appAuth{next: base, api: api, appID: options.AppID}
	auth.key.Store(options.Key)
	return newClient(api, transport.RequestLog(auth, log, "panel-github"), auth), nil
}

func newClient(api *url.URL, layered http.RoundTripper, auth *appAuth) *Client {
	return &Client{api: api, http: transport.NewClient(api, layered), auth: auth}
}

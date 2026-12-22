package github

import (
	"crypto/rsa"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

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

	owner, name string
	bot         int64
}

const requestTimeout = 30 * time.Second

func New(base http.RoundTripper, log io.Writer, options Options) (*Client, error) {
	api, err := url.Parse(strings.TrimSuffix(options.API, "/"))
	if err != nil {
		return nil, fmt.Errorf("the API URL: %w", err)
	}
	// The installation token rides on every request, so it never crosses in
	// the clear.
	if api.Scheme != "https" || api.Host == "" {
		return nil, fmt.Errorf("the API URL %q is not an https URL", options.API)
	}
	if options.AppID <= 0 {
		return nil, fmt.Errorf("the App id %d is not a GitHub App's", options.AppID)
	}
	auth := &appAuth{next: base, api: api, appID: options.AppID}
	auth.key.Store(options.Key)
	return newClient(api, transport.RequestLog(auth, log, "panel-github"), auth), nil
}

const maxRedirects = 10

func newClient(api *url.URL, layered http.RoundTripper, auth *appAuth) *Client {
	client := &http.Client{Transport: layered, Timeout: requestTimeout, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		// A redirect elsewhere is answered as it came, never followed with
		// GitHub's credential.
		if next.URL.Scheme != api.Scheme || next.URL.Host != api.Host {
			return http.ErrUseLastResponse
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}}
	return &Client{api: api, http: client, auth: auth}
}

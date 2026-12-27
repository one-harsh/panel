package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// What a key file failed on is said without a byte of what it holds.
func ParseKey(data []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("the key file holds no PEM-encoded key")
	}
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("the key file's RSA private key cannot be parsed")
		}
		return key, nil
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("the key file's private key cannot be parsed")
		}
		key, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("the key file's private key is not an RSA key, and a GitHub App signs with RSA")
		}
		return key, nil
	}
	return nil, errors.New("the key file's PEM block is not a private key")
}

// GitHub refuses a JWT that lives longer than ten minutes, and a clock behind
// its own makes a fresh one look issued in the future.
const (
	jwtBackdate = 60 * time.Second
	jwtLife     = 9 * time.Minute
	renewBefore = 5 * time.Minute
)

type installationToken struct {
	value   string
	expires time.Time
}

type appAuth struct {
	next  http.RoundTripper
	api   *url.URL
	appID int64
	// Making a token holds mu and signs with the key, so mu cannot guard the
	// key too.
	key atomic.Pointer[rsa.PrivateKey]

	mu   sync.Mutex
	mint func(ctx context.Context) (installationToken, error)
	held installationToken
}

type asAppKey struct{}

// GitHub's App endpoints, finding an installation and minting its token,
// take the App's JWT; everything else takes the installation token.
func asApp(ctx context.Context) context.Context { return context.WithValue(ctx, asAppKey{}, true) }

func (a *appAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	// The credential holds authority on GitHub alone, so a request anywhere
	// else, such as a redirect the client was not stopped from following,
	// goes without it.
	if !transport.SameOrigin(req.URL, a.api) {
		return a.next.RoundTrip(req)
	}
	if req.Context().Value(asAppKey{}) != nil {
		signed, err := a.jwt()
		if err != nil {
			return nil, refuse(req, err)
		}
		return a.next.RoundTrip(withCredential(req, signed))
	}
	current, err := a.token(req.Context(), "")
	if err != nil {
		return nil, refuse(req, err)
	}
	resp, err := a.next.RoundTrip(withCredential(req, current))
	replayable := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	if err != nil || resp.StatusCode != http.StatusUnauthorized || !replayable {
		return resp, err
	}
	// A token GitHub refuses may have expired or been revoked early, so it is
	// made again once and the request sent again; a second refusal stands.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, transport.MaxBody))
	resp.Body.Close()
	renewed, err := a.token(req.Context(), current)
	if err != nil {
		return nil, err
	}
	again := withCredential(req, renewed)
	if req.GetBody != nil {
		if again.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
	}
	return a.next.RoundTrip(again)
}

func withCredential(req *http.Request, credential string) *http.Request {
	signed := req.Clone(req.Context())
	signed.Header.Set("Authorization", "Bearer "+credential)
	return signed
}

func refuse(req *http.Request, err error) error {
	if req.Body != nil {
		req.Body.Close()
	}
	return err
}

func (a *appAuth) token(ctx context.Context, refused string) (string, error) {
	// Held until the token is made, so requests that need a new one at the
	// same time wait for one rather than each making their own.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mint == nil {
		return "", &surfacev1.NotPermitted{Message: "no installation token is held: none was made, or it was revoked"}
	}
	fresh := a.held.expires.IsZero() || time.Until(a.held.expires) > renewBefore
	if a.held.value != "" && a.held.value != refused && fresh {
		return a.held.value, nil
	}
	made, err := a.mint(ctx)
	if err != nil {
		return "", err
	}
	a.held = made
	return made.value, nil
}

func (a *appAuth) jwt() (string, error) {
	key := a.key.Load()
	if key == nil {
		return "", &surfacev1.NotPermitted{Message: "the App's key was dropped once its token was revoked"}
	}
	now := time.Now()
	claims, err := json.Marshal(struct {
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
		Issuer    string `json:"iss"`
	}{now.Add(-jwtBackdate).Unix(), now.Add(jwtLife).Unix(), strconv.FormatInt(a.appID, 10)})
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	signing := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(signing))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", &surfacev1.NotPermitted{Message: fmt.Sprintf("signing the App's JWT: %v", err)}
	}
	return signing + "." + encode(signature), nil
}

func (a *appAuth) holding() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.held.value != ""
}

// Once the token is revoked the review is over, so nothing is left that
// could act on GitHub, the App's key included.
func (a *appAuth) drop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.held, a.mint = installationToken{}, nil
	a.key.Store(nil)
}

type Access struct {
	Issues  bool
	React   bool
	Checks  bool
	Record  bool
	Resolve bool
	// Whether an approval or a request for changes counts towards merging, as it
	// does only from an account that can push.
	Request bool
}

type installation struct {
	ID          int64             `json:"id"`
	AppSlug     string            `json:"app_slug"`
	Permissions map[string]string `json:"permissions"`
}

func (i installation) grants(permission, level string) bool {
	granted := i.Permissions[permission]
	return granted == level || granted == "write"
}

// A name GitHub could not have given is refused before it becomes part of a
// request's path.
var (
	ownerName      = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	repositoryName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func (c *Client) Open(ctx context.Context, owner, name string) (Access, error) {
	if c.owner != "" {
		return Access{}, &surfacev1.NotPermitted{Message: fmt.Sprintf("the installation token for %s/%s is already made", c.owner, c.name)}
	}
	if !ownerName.MatchString(owner) || !repositoryName.MatchString(name) || name == "." || name == ".." {
		return Access{}, &surfacev1.NotThisAdapters{Message: fmt.Sprintf("%q/%q cannot name a repository on GitHub", owner, name)}
	}
	var found installation
	if err := c.call(asApp(ctx), http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/installation", nil, &found); err != nil {
		var unknown *surfacev1.NotThisAdapters
		if errors.As(err, &unknown) {
			unknown.Message = fmt.Sprintf("the App is not installed on %s/%s: %s", owner, name, unknown.Message)
		}
		return Access{}, err
	}
	var missing []string
	for _, needed := range []struct{ permission, level string }{{"pull_requests", "write"}, {"contents", "read"}} {
		if !found.grants(needed.permission, needed.level) {
			missing = append(missing, needed.level+" "+needed.permission)
		}
	}
	if len(missing) > 0 {
		return Access{}, &surfacev1.NotPermitted{Message: fmt.Sprintf(
			"the App's installation on %s/%s cannot %s", owner, name, strings.Join(missing, " or "))}
	}
	access := Access{Issues: found.grants("issues", "read"), React: found.grants("issues", "write"), Checks: found.grants("checks", "read") && found.grants("statuses", "read"),
		Record: found.grants("checks", "write"), Resolve: found.grants("contents", "write"), Request: found.grants("contents", "write")}
	// An extension is given only the authority its work needs: the token acts
	// on this one repository, whatever more the installation grants. GitHub
	// splits pull_requests: write no further, so the token could also edit the
	// pull request.
	permissions := map[string]string{"pull_requests": "write", "contents": "read"}
	if access.Issues {
		permissions["issues"] = "read"
	}
	// GitHub counts a comment on a pull request as an issue's.
	if access.React {
		permissions["issues"] = "write"
	}
	if access.Checks {
		permissions["checks"], permissions["statuses"] = "read", "read"
	}
	if access.Record {
		permissions["checks"] = "write"
	}
	// GitHub refuses to resolve a thread, even the App's own, without this.
	if access.Resolve {
		permissions["contents"] = "write"
	}
	body, err := json.Marshal(map[string]any{"repositories": []string{name}, "permissions": permissions})
	if err != nil {
		return Access{}, err
	}
	c.auth.mu.Lock()
	c.auth.mint = c.minting(found.ID, body)
	c.auth.mu.Unlock()
	if _, err := c.auth.token(ctx, ""); err != nil {
		return Access{}, err
	}
	// An App's bot user is <slug>[bot], and Panel's own comments are told
	// apart by its id.
	var bot struct {
		ID int64 `json:"id"`
	}
	if err := c.call(ctx, http.MethodGet, "/users/"+url.PathEscape(found.AppSlug+"[bot]"), nil, &bot); err != nil {
		// The App is installed on the repository, so a bot user GitHub does
		// not find is a read that failed, never a repository it does not hold.
		var unknown *surfacev1.NotThisAdapters
		if errors.As(err, &unknown) {
			err = &surfacev1.CouldNotRead{Message: "the App's bot user: " + unknown.Message}
		}
		return Access{}, err
	}
	// Without the id Panel's own comments would pass for people's, and a
	// review already published would be published again.
	if bot.ID == 0 {
		return Access{}, &surfacev1.CouldNotRead{Message: "the App's bot user: GitHub answered without an id"}
	}
	c.owner, c.name, c.bot, c.installation = owner, name, bot.ID, found.ID
	return access, nil
}

// The key stays in memory, never on disk, because an installation token
// lasts an hour and a review may outlast it.
func (c *Client) minting(installation int64, body []byte) func(ctx context.Context) (installationToken, error) {
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installation)
	return func(ctx context.Context) (installationToken, error) {
		var minted struct {
			Token     string    `json:"token"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		if err := c.call(asApp(ctx), http.MethodPost, path, body, &minted); err != nil {
			return installationToken{}, err
		}
		if minted.Token == "" {
			return installationToken{}, &surfacev1.CouldNotRead{Message: fmt.Sprintf("POST %s: GitHub answered without a token", path)}
		}
		return installationToken{value: minted.Token, expires: minted.ExpiresAt}, nil
	}
}

// The token held when the review is done would outlive it by up to an hour
// unless it is revoked. One replaced before then is not: GitHub refused it, or
// it was minutes from expiring by itself.
func (c *Client) Revoke(ctx context.Context) error {
	if !c.auth.holding() {
		return nil
	}
	if err := c.call(ctx, http.MethodDelete, "/installation/token", nil, nil); err != nil {
		return err
	}
	c.auth.drop()
	return nil
}

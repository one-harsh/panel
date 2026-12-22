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
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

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
)

type appAuth struct {
	next  http.RoundTripper
	appID int64

	mu    sync.Mutex
	key   *rsa.PrivateKey
	token string
}

func (a *appAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	credential, err := a.credential()
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, &surfacev1.NotPermitted{Message: err.Error()}
	}
	signed := req.Clone(req.Context())
	signed.Header.Set("Authorization", "Bearer "+credential)
	return a.next.RoundTrip(signed)
}

func (a *appAuth) credential() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.token != "":
		return a.token, nil
	case a.key == nil:
		return "", errors.New("the installation token was revoked, and the App's key was dropped once it was made")
	}
	return a.jwt()
}

func (a *appAuth) jwt() (string, error) {
	now := time.Now()
	claims, err := json.Marshal(struct {
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
		Issuer    string `json:"iss"`
	}{now.Add(-jwtBackdate).Unix(), now.Add(jwtLife).Unix(), strconv.FormatInt(a.appID, 10)})
	if err != nil {
		return "", err
	}
	// TODO: the live lane confirms GitHub takes the App id as a string iss.
	encode := base64.RawURLEncoding.EncodeToString
	signing := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(signing))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("signing the App's JWT: %w", err)
	}
	return signing + "." + encode(signature), nil
}

// The key holds authority over every installation of the App, so it is
// dropped once a token for this repository alone is made.
func (a *appAuth) hold(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.key, a.token = nil, token
}

func (a *appAuth) holding() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token != ""
}

func (a *appAuth) drop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.token = ""
}

type Access struct {
	Issues bool
	Checks bool
}

type installation struct {
	ID          int64             `json:"id"`
	Permissions map[string]string `json:"permissions"`
}

func (i installation) grants(permission string) bool {
	level := i.Permissions[permission]
	return level == "read" || level == "write"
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
	if err := c.call(ctx, http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/installation", nil, &found); err != nil {
		var unknown *surfacev1.NotThisAdapters
		if errors.As(err, &unknown) {
			unknown.Message = fmt.Sprintf("the App is not installed on %s/%s: %s", owner, name, unknown.Message)
		}
		return Access{}, err
	}
	var missing []string
	for _, needed := range []string{"pull_requests", "contents"} {
		if !found.grants(needed) {
			missing = append(missing, needed)
		}
	}
	if len(missing) > 0 {
		return Access{}, &surfacev1.NotPermitted{Message: fmt.Sprintf(
			"the App's installation on %s/%s cannot read %s", owner, name, strings.Join(missing, " or "))}
	}
	access := Access{Issues: found.grants("issues"), Checks: found.grants("checks") && found.grants("statuses")}
	// An extension is given only the authority its work needs: the token reads
	// this one repository, whatever more the installation grants.
	permissions := map[string]string{"pull_requests": "read", "contents": "read"}
	if access.Issues {
		permissions["issues"] = "read"
	}
	if access.Checks {
		permissions["checks"], permissions["statuses"] = "read", "read"
	}
	// TODO: publishing asks for pull requests and checks to write.
	body, err := json.Marshal(map[string]any{"repositories": []string{name}, "permissions": permissions})
	if err != nil {
		return Access{}, err
	}
	minting := fmt.Sprintf("/app/installations/%d/access_tokens", found.ID)
	var token struct {
		Token string `json:"token"`
	}
	if err := c.call(ctx, http.MethodPost, minting, body, &token); err != nil {
		return Access{}, err
	}
	if token.Token == "" {
		return Access{}, &surfacev1.CouldNotRead{Message: fmt.Sprintf("POST %s: GitHub answered without a token", minting)}
	}
	c.auth.hold(token.Token)
	c.owner, c.name = owner, name
	return access, nil
}

// An installation token outlives the review by up to an hour unless it is
// revoked when the review is done.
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

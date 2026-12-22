package github

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func verifiedClaims(t *testing.T, signed string, key *rsa.PublicKey) (issuer string, issued, expires int64) {
	t.Helper()
	parts := strings.Split(signed, ".")
	require.Len(t, parts, 3)
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"alg":"RS256","typ":"JWT"}`, string(header))
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims struct {
		Issuer    string `json:"iss"`
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
	}
	require.NoError(t, json.Unmarshal(payload, &claims))
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(t, err)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	require.NoError(t, rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature))
	return claims.Issuer, claims.IssuedAt, claims.ExpiresAt
}

func credentialSent(t *testing.T, f fixture) string {
	t.Helper()
	var sent string
	f.rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		sent = r.Header.Get("Authorization")
		return answer(200, "{}", nil), nil
	}).Once()
	require.NoError(t, read(f))
	return sent
}

func TestAppAuth_SignsAsTheAppUntilATokenIsHeldThenWithTheTokenAlone(t *testing.T) {
	f := newFixture(t)
	key := f.client.auth.key
	now := time.Now()

	signed, found := strings.CutPrefix(credentialSent(t, f), "Bearer ")
	require.True(t, found)
	issuer, issued, expires := verifiedClaims(t, signed, &key.PublicKey)
	assert.Equal(t, "42", issuer)
	assert.Less(t, issued, now.Unix(), "backdated for a clock behind GitHub's")
	assert.Greater(t, expires, now.Unix())
	assert.LessOrEqual(t, expires-issued, int64((10 * time.Minute).Seconds()))

	f.client.auth.hold(token)
	assert.Equal(t, "Bearer "+token, credentialSent(t, f))
	assert.Nil(t, f.client.auth.key, "the key is dropped once the token is made")
}

func TestAppAuth_NothingIsSentOnceTheTokenIsRevoked(t *testing.T) {
	f := opened(t)
	f.client.auth.drop()

	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, read(f), &refused)
}

func TestParseKey_TakesAnRSAKeyInEitherPEMForm(t *testing.T) {
	key := rsaKey(t)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	for name, block := range map[string]*pem.Block{
		"PKCS #1, as GitHub hands it out": {Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)},
		"PKCS #8":                         {Type: "PRIVATE KEY", Bytes: pkcs8},
	} {
		t.Run(name, func(t *testing.T) {
			parsed, err := ParseKey(pem.EncodeToMemory(block))
			require.NoError(t, err)
			assert.True(t, key.Equal(parsed))
		})
	}
}

func TestParseKey_RefusesWhatIsNotAnRSAKeyWithoutQuotingIt(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecPKCS8, err := x509.MarshalPKCS8PrivateKey(ec)
	require.NoError(t, err)
	secret := []byte("s3cr3t-key-material")

	for name, data := range map[string][]byte{
		"no PEM at all":           secret,
		"a PKCS #1 block of junk": pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: secret}),
		"a PKCS #8 block of junk": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret}),
		"an elliptic-curve key":   pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPKCS8}),
		"a certificate":           pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secret}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseKey(data)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), string(secret))
			assert.NotContains(t, err.Error(), base64.StdEncoding.EncodeToString(secret))
		})
	}
}

func TestNew_RefusesAnAPIThatWouldCarryTheTokenInTheClear(t *testing.T) {
	for _, refused := range []string{"http://api.github.com", "api.github.com", "https://", "://"} {
		_, err := New(NewMockRoundTripper(t), io.Discard, Options{API: refused, AppID: 1})
		assert.Error(t, err, refused)
	}
	_, err := New(NewMockRoundTripper(t), io.Discard, Options{API: api, AppID: 0})
	assert.ErrorContains(t, err, "App id")
}

const installed = `{"id":7,"app_slug":"panel-review","permissions":{"pull_requests":"write","contents":"read","issues":"read","checks":"write","statuses":"read","administration":"write"}}`

func minting(t *testing.T, asked *map[string]any) any {
	return mock.MatchedBy(func(r *http.Request) bool {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/7/access_tokens" {
			return false
		}
		sent, err := r.GetBody()
		require.NoError(t, err)
		body, err := io.ReadAll(sent)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(body, asked))
		return true
	})
}

func authorized(escapedPath, credential string) any {
	return mock.MatchedBy(func(r *http.Request) bool {
		return r.URL.EscapedPath() == escapedPath && strings.HasPrefix(r.Header.Get("Authorization"), credential)
	})
}

func TestOpen_MintsAReadOnlyTokenForThisRepositoryAloneAndDropsTheKey(t *testing.T) {
	f := newFixture(t)
	var minted map[string]any
	f.rt.EXPECT().RoundTrip(authorized("/repos/acme/shop/installation", "Bearer ey")).RunAndReturn(replying(200, installed, nil)).Once()
	f.rt.EXPECT().RoundTrip(minting(t, &minted)).RunAndReturn(replying(201, `{"token":"`+token+`","expires_at":"2026-12-21T13:00:00Z"}`, nil)).Once()

	access, err := f.client.Open(context.Background(), "acme", "shop")

	require.NoError(t, err)
	assert.Equal(t, Access{Issues: true, Checks: true}, access)
	assert.Equal(t, []any{"shop"}, minted["repositories"])
	assert.Equal(t, map[string]any{"pull_requests": "read", "contents": "read", "issues": "read", "checks": "read", "statuses": "read"}, minted["permissions"])
	assert.Nil(t, f.client.auth.key, "the key is dropped once the token is made")
	assert.Equal(t, token, f.client.auth.token)
}

func TestOpen_ReadsOnlyWhatTheInstallationGrants(t *testing.T) {
	f := newFixture(t)
	f.on(http.MethodGet, "/repos/acme/shop/installation", 200, `{"id":7,"app_slug":"p","permissions":{"pull_requests":"read","contents":"read","checks":"read"}}`, nil)
	var minted map[string]any
	f.rt.EXPECT().RoundTrip(minting(t, &minted)).RunAndReturn(replying(201, `{"token":"`+token+`"}`, nil)).Once()

	access, err := f.client.Open(context.Background(), "acme", "shop")

	require.NoError(t, err)
	assert.Equal(t, Access{}, access, "checks need statuses too, and issues were not granted")
	assert.Equal(t, map[string]any{"pull_requests": "read", "contents": "read"}, minted["permissions"])
}

func TestOpen_AnInstallationThatCannotReadTheChangeIsNotPermitted(t *testing.T) {
	f := newFixture(t)
	f.on(http.MethodGet, "/repos/acme/shop/installation", 200, `{"id":7,"permissions":{"issues":"read"}}`, nil)

	_, err := f.client.Open(context.Background(), "acme", "shop")

	var refused *surfacev1.NotPermitted
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Message, "pull_requests or contents")
}

func TestOpen_ARepositoryWithoutTheAppIsNotThisAdapters(t *testing.T) {
	f := newFixture(t)
	f.on(http.MethodGet, "/repos/acme/shop/installation", 404, `{"message":"Not Found"}`, nil)

	_, err := f.client.Open(context.Background(), "acme", "shop")

	var unknown *surfacev1.NotThisAdapters
	require.ErrorAs(t, err, &unknown)
	assert.Contains(t, unknown.Message, "not installed on acme/shop")
}

func TestOpen_ATokenGitHubDoesNotHandOverIsAFailedRead(t *testing.T) {
	f := newFixture(t)
	f.on(http.MethodGet, "/repos/acme/shop/installation", 200, installed, nil)
	f.on(http.MethodPost, "/app/installations/7/access_tokens", 201, `{}`, nil)

	_, err := f.client.Open(context.Background(), "acme", "shop")

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, err, &failed)
}

func TestOpen_ANameGitHubCouldNotHaveGivenNeverReachesARequest(t *testing.T) {
	for _, name := range [][2]string{{"..", "shop"}, {"acme", ".."}, {"acme", "."}, {"ac/me", "shop"}, {"acme", "sh?op"}, {"-acme", "shop"}, {"acme", ""}} {
		_, err := newFixture(t).client.Open(context.Background(), name[0], name[1])

		var unknown *surfacev1.NotThisAdapters
		assert.ErrorAs(t, err, &unknown, "%v", name)
	}
}

func TestOpen_OnlyOnce(t *testing.T) {
	f := opened(t)

	_, err := f.client.Open(context.Background(), "acme", "shop")

	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, err, &refused)
}

func TestRevoke_EndsTheTokenOnce(t *testing.T) {
	f := opened(t)
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == http.MethodDelete && r.URL.Path == "/installation/token" && r.Header.Get("Authorization") == "Bearer "+token
	})).RunAndReturn(replying(204, "", nil)).Once()

	require.NoError(t, f.client.Revoke(context.Background()))
	assert.False(t, f.client.auth.holding())
	require.NoError(t, f.client.Revoke(context.Background()), "nothing is left to revoke")
}

func TestRevoke_SaysWhenItFails(t *testing.T) {
	f := opened(t)
	f.on(http.MethodDelete, "/installation/token", 500, "", nil)

	assert.Error(t, f.client.Revoke(context.Background()))
}

func TestRevoke_NothingToRevokeBeforeATokenIsMade(t *testing.T) {
	assert.NoError(t, newFixture(t).client.Revoke(context.Background()))
}

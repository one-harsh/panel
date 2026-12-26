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
	"sync"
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

func credentialSent(t *testing.T, f fixture, ctx context.Context) string {
	t.Helper()
	var sent string
	f.rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		sent = r.Header.Get("Authorization")
		return answer(200, "{}", nil), nil
	}).Once()
	require.NoError(t, f.client.call(ctx, http.MethodGet, pullPath, nil, &struct{}{}))
	return sent
}

func TestAppAuth_SignsTheAppsEndpointsAsTheAppAndTheRestWithTheToken(t *testing.T) {
	f := opened(t)
	key := f.client.auth.key.Load()
	now := time.Now()

	signed, found := strings.CutPrefix(credentialSent(t, f, asApp(context.Background())), "Bearer ")
	require.True(t, found)
	issuer, issued, expires := verifiedClaims(t, signed, &key.PublicKey)
	assert.Equal(t, "42", issuer)
	assert.Less(t, issued, now.Unix(), "backdated for a clock behind GitHub's")
	assert.Greater(t, expires, now.Unix())
	assert.LessOrEqual(t, expires-issued, int64((10 * time.Minute).Seconds()))

	assert.Equal(t, "Bearer "+token, credentialSent(t, f, context.Background()))
}

const renewed = "ghs_thenexttokenthatmustneverleak"

func (f fixture) mints(credential string) {
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.Method == http.MethodPost && r.URL.Path == "/app/installations/7/access_tokens" && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey")
	})).RunAndReturn(replying(201, `{"token":"`+credential+`","expires_at":"`+time.Now().Add(time.Hour).Format(time.RFC3339)+`"}`, nil)).Once()
}

func (f fixture) asks(credential string, status int) {
	f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
		return r.URL.Path == pullPath && r.Header.Get("Authorization") == "Bearer "+credential
	})).RunAndReturn(replying(status, `{}`, nil)).Once()
}

func TestAppAuth_ATokenAboutToExpireIsMadeAgainFirst(t *testing.T) {
	f := holding(t, time.Now().Add(2*time.Minute))
	f.mints(renewed)
	f.asks(renewed, 200)

	require.NoError(t, read(f))
	assert.Equal(t, renewed, f.client.auth.held.value)
}

func TestAppAuth_ARefusedTokenIsMadeAgainOnceAndTheRequestSentAgain(t *testing.T) {
	f := opened(t)
	f.asks(token, 401)
	f.mints(renewed)
	f.asks(renewed, 200)

	require.NoError(t, read(f))
}

const together = 8

func readTogether(t *testing.T, f fixture) {
	t.Helper()
	var reading sync.WaitGroup
	for range together {
		reading.Go(func() { assert.NoError(t, read(f)) })
	}
	reading.Wait()
}

func TestAppAuth_RequestsThatFindTheTokenAboutToExpireMakeOneBetweenThem(t *testing.T) {
	f := holding(t, time.Now().Add(2*time.Minute))
	f.rt.EXPECT().RoundTrip(to(http.MethodPost, "/app/installations/7/access_tokens")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		// Long enough for the others to come asking while it is made.
		time.Sleep(50 * time.Millisecond)
		return answer(201, `{"token":"`+renewed+`"}`, nil), nil
	}).Once()
	f.rt.EXPECT().RoundTrip(authorized(pullPath, "Bearer "+renewed)).RunAndReturn(replying(200, `{}`, nil)).Times(together)

	readTogether(t, f)
}

func TestAppAuth_RequestsRefusedTogetherMakeOneTokenBetweenThem(t *testing.T) {
	f := opened(t)
	var refused sync.WaitGroup
	refused.Add(together)
	f.rt.EXPECT().RoundTrip(authorized(pullPath, "Bearer "+token)).RunAndReturn(func(*http.Request) (*http.Response, error) {
		refused.Done()
		refused.Wait()
		return answer(401, `{}`, nil), nil
	}).Times(together)
	f.mints(renewed)
	f.rt.EXPECT().RoundTrip(authorized(pullPath, "Bearer "+renewed)).RunAndReturn(replying(200, `{}`, nil)).Times(together)

	readTogether(t, f)
}

func TestAppAuth_ATokenMadeWhileTheCredentialIsDroppedIsNotKept(t *testing.T) {
	f := holding(t, time.Now().Add(2*time.Minute))
	var dropping sync.WaitGroup
	f.rt.EXPECT().RoundTrip(to(http.MethodPost, "/app/installations/7/access_tokens")).RunAndReturn(func(*http.Request) (*http.Response, error) {
		dropping.Go(f.client.auth.drop)
		time.Sleep(50 * time.Millisecond)
		return answer(201, `{"token":"`+renewed+`"}`, nil), nil
	}).Once()

	_, err := f.client.auth.token(context.Background(), "")

	require.NoError(t, err)
	dropping.Wait()
	assert.False(t, f.client.auth.holding())
}

func TestAppAuth_ASecondRefusalStands(t *testing.T) {
	f := opened(t)
	f.asks(token, 401)
	f.mints(renewed)
	f.asks(renewed, 401)

	var refused *surfacev1.NotPermitted
	require.ErrorAs(t, read(f), &refused)
	assert.Contains(t, refused.Message, "even once made again")
}

func TestAppAuth_TheCredentialGoesToTheAPIAlone(t *testing.T) {
	f := opened(t)
	for _, elsewhere := range []string{"https://elsewhere.test/repos", "http://api.github.test/repos"} {
		f.rt.EXPECT().RoundTrip(mock.MatchedBy(func(r *http.Request) bool {
			return r.URL.String() == elsewhere && r.Header.Get("Authorization") == ""
		})).RunAndReturn(replying(200, "", nil)).Once()
		req, err := http.NewRequest(http.MethodGet, elsewhere, nil)
		require.NoError(t, err)

		resp, err := f.client.auth.RoundTrip(req)

		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
}

func TestClient_NeverFollowsARedirectElsewhere(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath, 302, `{"message":"moved"}`, http.Header{"Location": {"https://elsewhere.test/steal"}})

	var failed *surfacev1.CouldNotRead
	require.ErrorAs(t, read(f), &failed)
	assert.Contains(t, failed.Message, "302")
}

func TestClient_FollowsARedirectOnTheAPI(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, pullPath, 301, ``, http.Header{"Location": {api + "/repositories/1/pulls/42"}})
	f.on(http.MethodGet, "/repositories/1/pulls/42", 200, `{}`, nil)

	assert.NoError(t, read(f))
}

func TestAppAuth_NothingIsSentOnceTheTokenIsRevoked(t *testing.T) {
	f := opened(t)
	f.client.auth.drop()

	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, read(f), &refused)
	assert.ErrorAs(t, f.client.call(asApp(context.Background()), http.MethodGet, "/app", nil, nil), &refused, "nor as the App")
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

func TestOpen_MintsATokenForThisRepositoryAloneThatWritesOnlyTheReview(t *testing.T) {
	f := newFixture(t)
	var minted map[string]any
	expires := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	f.rt.EXPECT().RoundTrip(authorized("/repos/acme/shop/installation", "Bearer ey")).RunAndReturn(replying(200, installed, nil)).Once()
	f.rt.EXPECT().RoundTrip(minting(t, &minted)).RunAndReturn(replying(201, `{"token":"`+token+`","expires_at":"`+expires.Format(time.RFC3339)+`"}`, nil)).Once()
	f.rt.EXPECT().RoundTrip(authorized("/users/panel-review%5Bbot%5D", "Bearer "+token)).RunAndReturn(replying(200, `{"id":900,"login":"panel-review[bot]"}`, nil)).Once()

	access, err := f.client.Open(context.Background(), "acme", "shop")

	require.NoError(t, err)
	assert.Equal(t, Access{Issues: true, Checks: true, Record: true}, access)
	assert.Equal(t, []any{"shop"}, minted["repositories"])
	assert.Equal(t, map[string]any{"pull_requests": "write", "contents": "read", "issues": "read", "checks": "write", "statuses": "read"}, minted["permissions"])
	assert.Equal(t, installationToken{value: token, expires: expires}, f.client.auth.held)
	assert.NotNil(t, f.client.auth.key.Load(), "kept to make the token again")
	assert.Equal(t, bot, f.client.bot)
	assert.Equal(t, int64(7), f.client.installation)
}

func TestOpen_AsksOnlyForWhatTheInstallationGrantsAndItsWorkNeeds(t *testing.T) {
	for name, tc := range map[string]struct {
		granted string
		access  Access
		asked   map[string]any
	}{
		"checks to read, which need statuses too":                      {`,"checks":"read"`, Access{}, map[string]any{"pull_requests": "write", "contents": "read"}},
		"checks to write, for the record alone":                        {`,"checks":"write"`, Access{Record: true}, map[string]any{"pull_requests": "write", "contents": "read", "checks": "write"}},
		"contents to write, for resolving and for requests that count": {`,"contents":"write"`, Access{Resolve: true, Request: true}, map[string]any{"pull_requests": "write", "contents": "write"}},
		"issues to write, for reacting":                                {`,"issues":"write"`, Access{Issues: true, React: true}, map[string]any{"pull_requests": "write", "contents": "read", "issues": "write"}},
		"checks and statuses to read":                                  {`,"checks":"read","statuses":"read"`, Access{Checks: true}, map[string]any{"pull_requests": "write", "contents": "read", "checks": "read", "statuses": "read"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.on(http.MethodGet, "/repos/acme/shop/installation", 200, `{"id":7,"app_slug":"p","permissions":{"pull_requests":"write","contents":"read"`+tc.granted+`}}`, nil)
			var minted map[string]any
			f.rt.EXPECT().RoundTrip(minting(t, &minted)).RunAndReturn(replying(201, `{"token":"`+token+`"}`, nil)).Once()
			f.rt.EXPECT().RoundTrip(mock.Anything).RunAndReturn(replying(200, `{"id":1}`, nil)).Once()

			access, err := f.client.Open(context.Background(), "acme", "shop")

			require.NoError(t, err)
			assert.Equal(t, tc.access, access)
			assert.Equal(t, tc.asked, minted["permissions"])
		})
	}
}

func TestOpen_AnInstallationThatCannotReadTheChangeOrPublishIsNotPermitted(t *testing.T) {
	for permissions, missing := range map[string]string{
		`{"issues":"read"}`:                          "cannot write pull_requests or read contents",
		`{"pull_requests":"read","contents":"read"}`: "cannot write pull_requests",
		`{"pull_requests":"write"}`:                  "cannot read contents",
	} {
		f := newFixture(t)
		f.on(http.MethodGet, "/repos/acme/shop/installation", 200, `{"id":7,"permissions":`+permissions+`}`, nil)

		_, err := f.client.Open(context.Background(), "acme", "shop")

		var refused *surfacev1.NotPermitted
		require.ErrorAs(t, err, &refused)
		assert.True(t, strings.HasSuffix(refused.Message, missing), refused.Message)
	}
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

func TestOpen_ABotUserGitHubDoesNotFindOrGivesNoIdIsAFailedRead(t *testing.T) {
	for status, body := range map[int]string{404: `{"message":"Not Found"}`, 200: `{"login":"panel-review[bot]"}`} {
		f := newFixture(t)
		f.on(http.MethodGet, "/repos/acme/shop/installation", 200, installed, nil)
		f.mints(token)
		f.on(http.MethodGet, "/users/panel-review[bot]", status, body, nil)

		_, err := f.client.Open(context.Background(), "acme", "shop")

		var failed *surfacev1.CouldNotRead
		require.ErrorAs(t, err, &failed)
		assert.Contains(t, failed.Message, "bot user")
	}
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
	assert.Nil(t, f.client.auth.key.Load(), "nothing is left that could act on GitHub")
	require.NoError(t, f.client.Revoke(context.Background()), "nothing is left to revoke")
}

func TestRevoke_SaysWhenItFails(t *testing.T) {
	f := opened(t)
	f.on(http.MethodDelete, "/installation/token", 500, "", nil)

	assert.Error(t, f.client.Revoke(context.Background()))
	assert.True(t, f.client.auth.holding(), "a token not revoked is still held, to be revoked again")
}

func TestRevoke_NothingToRevokeBeforeATokenIsMade(t *testing.T) {
	assert.NoError(t, newFixture(t).client.Revoke(context.Background()))
}

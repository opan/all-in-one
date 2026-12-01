package handler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/all-in-one/internal/authnz/model"
	"github.com/all-in-one/internal/config"
	"github.com/all-in-one/internal/tester"
	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zitadel/oidc/v3/pkg/client/rp"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

// fakeGoogle is a minimal OpenID provider: discovery, keys and a token
// endpoint that checks PKCE and returns an ID token for `account`.
type fakeGoogle struct {
	t         *testing.T
	server    *httptest.Server
	key       *rsa.PrivateKey
	clientID  string
	mu        sync.Mutex
	challenge string
	account   googleAccount
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	f := &fakeGoogle{t: t, key: key, clientID: "test-client"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 f.server.URL,
			"authorization_endpoint": f.server.URL + "/authorize",
			"token_endpoint":         f.server.URL + "/token",
			"jwks_uri":               f.server.URL + "/keys",
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		f.mu.Lock()
		acct, challenge := f.account, f.challenge
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.PostForm.Get("code") != "good-code" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer", "expires_in": 3600,
			"id_token": f.idToken(acct),
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGoogle) idToken(acct googleAccount) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	require.NoError(f.t, err)
	now := time.Now()
	claims := map[string]any{
		"iss": f.server.URL, "sub": acct.Subject, "aud": f.clientID,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"email": acct.Email, "email_verified": acct.EmailVerified, "name": acct.Name,
	}
	payload, _ := json.Marshal(claims)
	sig, err := signer.Sign(payload)
	require.NoError(f.t, err)
	out, err := sig.CompactSerialize()
	require.NoError(f.t, err)
	return out
}

type googleEnv struct {
	*recoveryEnv
	google *fakeGoogle
}

func newGoogleEnv(t *testing.T) *googleEnv {
	e := newRecoveryEnv(t)
	f := newFakeGoogle(t)
	e.h.config.Auth.Google = config.GoogleLoginConfig{ClientID: f.clientID, ClientSecret: "secret"}
	e.h.config.RBAC.AdminUsername = "admin"
	e.h.google = &googleLogin{build: func(ctx context.Context) (rp.RelyingParty, error) {
		return rp.NewRelyingPartyOIDC(ctx, f.server.URL, f.clientID, "secret", e.h.config.GoogleRedirectURL(),
			[]string{oidc.ScopeOpenID, oidc.ScopeEmail, oidc.ScopeProfile}, e.h.googleOptions()...)
	}}
	return &googleEnv{recoveryEnv: e, google: f}
}

// noRedirects returns a browser that stops at each redirect, keeping cookies.
func (e *googleEnv) browser() *http.Client {
	c := e.client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func (e *googleEnv) get(c *http.Client, path string) *http.Response {
	e.t.Helper()
	res, err := c.Get(e.server.URL + path)
	require.NoError(e.t, err)
	res.Body.Close()
	return res
}

// signIn runs start → Google → callback as `acct` and returns where the
// callback redirected to.
func (e *googleEnv) signIn(c *http.Client, acct googleAccount, next string) string {
	e.t.Helper()
	path := "/api/v1/auth/google/start"
	if next != "" {
		path += "?next=" + url.QueryEscape(next)
	}
	res := e.get(c, path)
	require.Equal(e.t, http.StatusFound, res.StatusCode)
	authURL, err := url.Parse(res.Header.Get("Location"))
	require.NoError(e.t, err)
	require.True(e.t, strings.HasPrefix(authURL.String(), e.google.server.URL+"/authorize"), authURL.String())
	q := authURL.Query()
	assert.Equal(e.t, "S256", q.Get("code_challenge_method"))
	assert.Equal(e.t, "https://aio.example.com/api/v1/auth/google/callback", q.Get("redirect_uri"))
	assert.Equal(e.t, "select_account", q.Get("prompt"))

	e.google.mu.Lock()
	e.google.challenge = q.Get("code_challenge")
	e.google.account = acct
	e.google.mu.Unlock()

	res = e.get(c, "/api/v1/auth/google/callback?code=good-code&state="+url.QueryEscape(q.Get("state")))
	require.Equal(e.t, http.StatusFound, res.StatusCode)
	return res.Header.Get("Location")
}

func (e *googleEnv) me(c *http.Client) (int, model.User) {
	res := e.do(c, http.MethodGet, "/api/v1/users/me", nil)
	var u model.User
	if res.Status == http.StatusOK {
		_ = json.Unmarshal(res.Data, &u)
	}
	return res.Status, u
}

func (e *googleEnv) identities(userID string) []model.UserIdentity {
	var ids []model.UserIdentity
	require.NoError(e.t, e.db.Select(&ids, "SELECT id, user_id, provider, subject, email, created_at, last_login_at FROM user_identities WHERE user_id = ?", userID))
	return ids
}

var budiGoogle = googleAccount{Subject: "g-123", Email: "Budi.Santoso@gmail.com", EmailVerified: true, Name: "Budi Santoso"}

func TestGoogle_NewUserIsCreatedAndSignedIn(t *testing.T) {
	e := newGoogleEnv(t)
	c := e.browser()

	loc := e.signIn(c, budiGoogle, "/oauth/login?authRequestID=abc")
	assert.Equal(t, "/oauth/login?authRequestID=abc", loc)

	status, me := e.me(c)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "budi.santoso", me.Username)
	assert.Equal(t, "budi.santoso@gmail.com", me.Email)
	assert.Equal(t, "Budi Santoso", me.Name)
	assert.NotNil(t, me.EmailVerifiedAt)

	ids := e.identities(me.ID.String())
	require.Len(t, ids, 1)
	assert.Equal(t, "google", ids[0].Provider)
	assert.Equal(t, "g-123", ids[0].Subject)

	// A second sign-in finds the same user, wherever Google's email went.
	c2 := e.browser()
	moved := budiGoogle
	moved.Email = "budi@new.example.com"
	assert.Equal(t, "/home", e.signIn(c2, moved, ""))
	_, again := e.me(c2)
	assert.Equal(t, me.ID, again.ID)
	ids = e.identities(me.ID.String())
	require.Len(t, ids, 1)
	assert.Equal(t, "budi@new.example.com", *ids[0].Email)
	assert.NotNil(t, ids[0].LastLoginAt)

	// No password works for an account made with Google.
	res, _ := e.login(e.client(), "budi.santoso", "")
	assert.NotEqual(t, http.StatusCreated, res.Status)
}

func TestGoogle_LinksUserWithSameVerifiedEmail(t *testing.T) {
	e := newGoogleEnv(t)
	existing := e.addUser("budi", "password-123", "budi.santoso@gmail.com")
	c := e.browser()

	assert.Equal(t, "/home", e.signIn(c, budiGoogle, ""))
	_, me := e.me(c)
	assert.Equal(t, existing.ID, me.ID)
	assert.Len(t, e.identities(existing.ID.String()), 1)

	// The password still works.
	res, _ := e.login(e.client(), "budi", "password-123")
	assert.Equal(t, http.StatusCreated, res.Status)

	// A different Google account with the same email can't take it over.
	other := budiGoogle
	other.Subject = "g-999"
	assert.Equal(t, "/login?google_error=other_account", e.signIn(e.browser(), other, ""))
}

func TestGoogle_Refusals(t *testing.T) {
	e := newGoogleEnv(t)
	// An aio account holds this email but never confirmed it.
	u := e.addUser("siti", "password-123", "")
	require.NoError(t, e.store.UserRepo().UpdateEmail(tester.ContextWithLogger(), u.ID, "siti@gmail.com"))
	blocked := e.addUser("joko", "password-123", "joko@gmail.com")
	require.NoError(t, e.store.UserRepo().SetBlocked(tester.ContextWithLogger(), blocked.ID, true))

	tests := []struct {
		name string
		acct googleAccount
		want string
	}{
		{"email unverified at Google", googleAccount{Subject: "g-1", Email: "new@gmail.com", EmailVerified: false}, "email_unverified"},
		{"no email", googleAccount{Subject: "g-2", EmailVerified: true}, "email_unverified"},
		{"email on an unverified aio account", googleAccount{Subject: "g-3", Email: "SITI@gmail.com", EmailVerified: true}, "email_in_use"},
		{"blocked user", googleAccount{Subject: "g-4", Email: "joko@gmail.com", EmailVerified: true}, "blocked"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := e.browser()
			loc := e.signIn(c, tt.acct, "/oauth/login?authRequestID=x")
			assert.Equal(t, "/login?"+url.Values{"google_error": {tt.want}, "next": {"/oauth/login?authRequestID=x"}}.Encode(), loc)
			status, _ := e.me(c)
			assert.Equal(t, http.StatusUnauthorized, status)
		})
	}
	var n int
	require.NoError(t, e.db.Get(&n, "SELECT COUNT(*) FROM user_identities"))
	assert.Zero(t, n)
}

func TestGoogle_TwoFactorUserGetsChallenge(t *testing.T) {
	e := newGoogleEnv(t)
	u := e.addUser("budi", "password-123", "budi.santoso@gmail.com")
	_, err := e.db.Exec("UPDATE users SET totp_enabled = 1 WHERE id = ?", u.ID.String())
	require.NoError(t, err)
	c := e.browser()

	loc := e.signIn(c, budiGoogle, "/settings")
	prefix := "/login?next=%2Fsettings#google_2fa="
	require.True(t, strings.HasPrefix(loc, prefix), loc)
	token, err := url.QueryUnescape(strings.TrimPrefix(loc, prefix))
	require.NoError(t, err)
	_, user, _, err := e.h.validateChallengeToken(tester.ContextWithLogger(), token)
	require.NoError(t, err)
	assert.Equal(t, u.ID, user.ID)

	status, _ := e.me(c)
	assert.Equal(t, http.StatusUnauthorized, status, "no session before the 2FA code")
}

func TestGoogle_UsernameAvoidsTakenAndReserved(t *testing.T) {
	e := newGoogleEnv(t)
	e.addUser("budi.santoso", "password-123", "")

	_, me := func() (int, model.User) { c := e.browser(); e.signIn(c, budiGoogle, ""); return e.me(c) }()
	assert.Regexp(t, `^budi\.santoso\d{4}$`, me.Username)

	c := e.browser()
	e.signIn(c, googleAccount{Subject: "g-admin", Email: "admin@gmail.com", EmailVerified: true}, "")
	_, admin := e.me(c)
	assert.Regexp(t, `^admin\d{4}$`, admin.Username)

	c = e.browser()
	e.signIn(c, googleAccount{Subject: "g-x", Email: "+++@gmail.com", EmailVerified: true}, "")
	_, odd := e.me(c)
	assert.Equal(t, "user", odd.Username)
}

func TestGoogle_CallbackFailures(t *testing.T) {
	e := newGoogleEnv(t)

	// Back from Google without having started here: no state cookie.
	res := e.get(e.browser(), "/api/v1/auth/google/callback?code=good-code&state=abc.Lw")
	assert.Equal(t, http.StatusFound, res.StatusCode)
	assert.Equal(t, "/login?google_error=failed&next=%2F", res.Header.Get("Location"))

	// The user cancelled at Google.
	c := e.browser()
	start := e.get(c, "/api/v1/auth/google/start?next=%2Fhome")
	authURL, _ := url.Parse(start.Header.Get("Location"))
	state := authURL.Query().Get("state")
	res = e.get(c, "/api/v1/auth/google/callback?error=access_denied&state="+url.QueryEscape(state))
	assert.Equal(t, "/login?google_error=cancelled&next=%2Fhome", res.Header.Get("Location"))

	// A wrong code (or PKCE verifier) fails the exchange.
	c = e.browser()
	start = e.get(c, "/api/v1/auth/google/start")
	authURL, _ = url.Parse(start.Header.Get("Location"))
	e.google.mu.Lock()
	e.google.challenge = authURL.Query().Get("code_challenge")
	e.google.mu.Unlock()
	res = e.get(c, "/api/v1/auth/google/callback?code=bad-code&state="+url.QueryEscape(authURL.Query().Get("state")))
	assert.Equal(t, "/login?google_error=failed", res.Header.Get("Location"))
}

func TestGoogle_NextIsNotAnOpenRedirect(t *testing.T) {
	e := newGoogleEnv(t)
	for _, next := range []string{"//evil.example.com", "https://evil.example.com", "/\\evil.example.com"} {
		assert.Equal(t, "/home", e.signIn(e.browser(), budiGoogle, next), next)
	}
}

func TestGoogle_NotConfigured(t *testing.T) {
	e := newRecoveryEnv(t)
	for _, p := range []string{"/api/v1/auth/google/start", "/api/v1/auth/google/callback?code=x&state=y"} {
		res, err := http.Get(e.server.URL + p)
		require.NoError(t, err)
		res.Body.Close()
		assert.Equal(t, http.StatusNotFound, res.StatusCode, p)
	}
}

func TestGoogle_DiscoveryFailureIsRetried(t *testing.T) {
	e := newGoogleEnv(t)
	real := e.h.google.build
	calls := 0
	e.h.google.build = func(ctx context.Context) (rp.RelyingParty, error) {
		calls++
		if calls == 1 {
			return nil, assert.AnError
		}
		return real(ctx)
	}
	res := e.get(e.browser(), "/api/v1/auth/google/start")
	assert.Equal(t, "/login?google_error=unavailable", res.Header.Get("Location"))
	assert.Equal(t, "/home", e.signIn(e.browser(), budiGoogle, ""))
}

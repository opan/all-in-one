package handler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/all-in-one/internal/authnz/model"
	"github.com/all-in-one/internal/logging"
	"github.com/google/uuid"
	"github.com/zitadel/oidc/v3/pkg/client/rp"
	httphelper "github.com/zitadel/oidc/v3/pkg/http"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Google login: aio is an OpenID Connect client of Google (authorization code
// flow with PKCE). The browser goes to /auth/google/start, signs in at Google
// and comes back to /auth/google/callback, which signs it in to aio and
// redirects to the page it came from. See docs/adr/USER_AUTHENTICATION_ADR.md (ADR-005).

const (
	googleIssuer     = "https://accounts.google.com"
	googleCookiePath = "/api/v1/auth/google"
	// googleFlowTTL bounds the time between leaving for Google and coming back.
	googleFlowTTL = 10 * time.Minute
)

// Reasons a Google sign-in is refused; the login page shows a sentence for
// each code (google_error=<code>).
var (
	errGoogleEmailUnverified = errors.New("google account has no verified email")
	errGoogleEmailInUse      = errors.New("email belongs to an aio account whose email is not verified")
	errGoogleOtherAccount    = errors.New("aio account is linked to a different google account")
	errGoogleBlocked         = errors.New("account is blocked")
)

func googleErrorCode(err error) string {
	switch {
	case errors.Is(err, errGoogleEmailUnverified):
		return "email_unverified"
	case errors.Is(err, errGoogleEmailInUse):
		return "email_in_use"
	case errors.Is(err, errGoogleOtherAccount):
		return "other_account"
	case errors.Is(err, errGoogleBlocked):
		return "blocked"
	default:
		return "failed"
	}
}

// googleLogin holds the Google relying party. It is built on first use, not at
// startup, so aio still starts when Google's discovery document can't be read;
// a failed build is retried on the next sign-in.
type googleLogin struct {
	mu    sync.Mutex
	party rp.RelyingParty
	build func(ctx context.Context) (rp.RelyingParty, error)
}

func (g *googleLogin) relyingParty(ctx context.Context) (rp.RelyingParty, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.party != nil {
		return g.party, nil
	}
	party, err := g.build(ctx)
	if err != nil {
		return nil, err
	}
	g.party = party
	return party, nil
}

// newGoogleLogin returns nil when Google login isn't configured.
func (h *Handler) newGoogleLogin() *googleLogin {
	g := h.config.Auth.Google
	if !g.Enabled() {
		return nil
	}
	return &googleLogin{build: func(ctx context.Context) (rp.RelyingParty, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return rp.NewRelyingPartyOIDC(ctx, googleIssuer, g.ClientID, g.ClientSecret,
			h.config.GoogleRedirectURL(), []string{oidc.ScopeOpenID, oidc.ScopeEmail, oidc.ScopeProfile},
			h.googleOptions()...)
	}}
}

// googleOptions keeps the state and PKCE verifier in encrypted cookies scoped
// to the Google endpoints, and sends errors back to the login page.
func (h *Handler) googleOptions() []rp.Option {
	cookieOpts := []httphelper.CookieHandlerOpt{
		httphelper.WithPath(googleCookiePath),
		httphelper.WithMaxAge(int(googleFlowTTL.Seconds())),
	}
	if !h.config.Auth.SecureCookie {
		cookieOpts = append(cookieOpts, httphelper.WithUnsecure())
	}
	cookies := httphelper.NewCookieHandler(h.googleCookieKey("hash"), h.googleCookieKey("encrypt"), cookieOpts...)
	return []rp.Option{
		rp.WithPKCE(cookies),
		rp.WithVerifierOpts(rp.WithIssuedAtOffset(time.Minute)),
		rp.WithErrorHandler(func(w http.ResponseWriter, r *http.Request, errorType, errorDesc, state string) {
			// Google's error, e.g. access_denied when the user cancels.
			logging.GetLoggerFromContext(r.Context()).Info().Str("error", errorType).Str("description", errorDesc).Msg("google sign-in returned an error")
			code := "failed"
			if errorType == "access_denied" {
				code = "cancelled"
			}
			h.googleFail(w, r, nextFromGoogleState(state), code, code)
		}),
		rp.WithUnauthorizedHandler(func(w http.ResponseWriter, r *http.Request, desc, state string) {
			// A missing/expired state or PKCE cookie, or a failed code exchange
			// or ID token check.
			logging.GetLoggerFromContext(r.Context()).Warn().Str("reason", desc).Msg("google sign-in failed")
			if state == "" {
				// No state cookie (expired, or another browser): still go back
				// to the page in the returned state; safeNextPath vets it.
				state = r.URL.Query().Get("state")
			}
			h.googleFail(w, r, nextFromGoogleState(state), "failed", "invalid_callback")
		}),
	}
}

// googleCookieKey derives a 32-byte cookie key from the JWT secret, so Google
// login needs no extra secret of its own.
func (h *Handler) googleCookieKey(purpose string) []byte {
	sum := sha256.Sum256([]byte("aio google login cookie " + purpose + "\x00" + h.config.Auth.JWTSecret))
	return sum[:]
}

// GoogleStart sends the browser to Google's sign-in, remembering ?next= (the
// page to return to) in the state.
func (h *Handler) GoogleStart(w http.ResponseWriter, r *http.Request) {
	if h.google == nil {
		http.NotFound(w, r)
		return
	}
	next := safeNextPath(r.URL.Query().Get("next"))
	party, err := h.google.relyingParty(r.Context())
	if err != nil {
		logging.GetLoggerFromContext(r.Context()).Error().Err(err).Msg("google sign-in unavailable")
		h.googleFail(w, r, next, "unavailable", "unavailable")
		return
	}
	state, err := newGoogleState(next)
	if err != nil {
		h.googleFail(w, r, next, "failed", "state")
		return
	}
	rp.AuthURLHandler(func() string { return state }, party, rp.WithPromptURLParam("select_account"))(w, r)
}

// GoogleCallback finishes the sign-in Google redirected back from.
func (h *Handler) GoogleCallback(w http.ResponseWriter, r *http.Request) {
	if h.google == nil {
		http.NotFound(w, r)
		return
	}
	party, err := h.google.relyingParty(r.Context())
	if err != nil {
		logging.GetLoggerFromContext(r.Context()).Error().Err(err).Msg("google sign-in unavailable")
		h.googleFail(w, r, "", "unavailable", "unavailable")
		return
	}
	rp.CodeExchangeHandler(h.googleSignedIn, party)(w, r)
}

// googleAccount is what aio uses from Google's ID token.
type googleAccount struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

// googleSignedIn runs once Google's ID token is verified: find or create the
// aio user, then start a session (or ask for the 2FA code) and go back to
// where the user started.
func (h *Handler) googleSignedIn(w http.ResponseWriter, r *http.Request, tokens *oidc.Tokens[*oidc.IDTokenClaims], state string, _ rp.RelyingParty) {
	ctx := r.Context()
	log := logging.GetLoggerFromContext(ctx)
	next := nextFromGoogleState(state)
	claims := tokens.IDTokenClaims

	user, result, err := h.resolveGoogleUser(ctx, googleAccount{
		Subject:       claims.Subject,
		Email:         claims.Email,
		EmailVerified: bool(claims.EmailVerified),
		Name:          claims.Name,
	})
	if err != nil {
		code := googleErrorCode(err)
		if code == "failed" {
			log.Error().Err(err).Msg("google sign-in: failed to find or create user")
		} else {
			log.Info().Err(err).Msg("google sign-in refused")
		}
		h.googleFail(w, r, next, code, code)
		return
	}

	if user.TOTPEnabled {
		token, _, err := h.new2FAChallenge(r, user, false)
		if err != nil {
			h.googleFail(w, r, next, "failed", "2fa_challenge")
			return
		}
		h.metrics.googleLogins.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "2fa_required")))
		// The challenge goes in the fragment, which browsers don't send to
		// servers or in Referer headers; the login page reads and clears it.
		http.Redirect(w, r, loginPageURL(next, nil)+"#google_2fa="+url.QueryEscape(token), http.StatusFound)
		return
	}

	if err := h.startSession(w, r, user, false); err != nil {
		log.Error().Err(err).Msg("google sign-in: failed to create session")
		h.googleFail(w, r, next, "failed", "session")
		return
	}
	h.metrics.googleLogins.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	log.Info().Str("user_id", user.ID.String()).Str("result", result).Msg("google sign-in succeeded")

	target := next
	if target == "" {
		target = "/home"
	}
	if h.shouldPromptEmail(ctx, user) {
		target = "/add-email?next=" + url.QueryEscape(target)
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// resolveGoogleUser finds the aio user for a Google account, linking or
// creating one on first sign-in. The result names which happened.
//
//   - Linked before: that user.
//   - Not linked, and an aio user has the same email, verified: link them.
//     Google must say the email is verified too.
//   - Not linked, and the email is on an aio user but not verified there:
//     refused, so nobody takes over an account by claiming its address.
//   - Otherwise: a new aio user with the Google email, already verified.
func (h *Handler) resolveGoogleUser(ctx context.Context, acct googleAccount) (model.User, string, error) {
	ids := h.storage.IdentityRepo()
	users := h.storage.UserRepo()
	now := time.Now().UTC()

	email, emailOK := normalizeEmail(acct.Email)
	var emailPtr *string
	if emailOK {
		emailPtr = &email
	}

	link, err := ids.Find(ctx, model.IdentityProviderGoogle, acct.Subject)
	switch {
	case err == nil:
		user, err := users.Find(ctx, link.UserID)
		if err != nil {
			return model.User{}, "", fmt.Errorf("find linked user: %w", err)
		}
		if err := h.checkGoogleUserAllowed(user); err != nil {
			return model.User{}, "", err
		}
		if err := ids.Touch(ctx, link.ID, emailPtr, now); err != nil {
			return model.User{}, "", fmt.Errorf("touch identity: %w", err)
		}
		return user, "existing", nil
	case !errors.Is(err, sql.ErrNoRows):
		return model.User{}, "", fmt.Errorf("find identity: %w", err)
	}

	if !emailOK || !acct.EmailVerified {
		return model.User{}, "", errGoogleEmailUnverified
	}

	newLink := model.UserIdentity{
		ID:          uuid.New(),
		Provider:    model.IdentityProviderGoogle,
		Subject:     acct.Subject,
		Email:       emailPtr,
		CreatedAt:   now,
		LastLoginAt: &now,
	}

	user, err := users.FindByVerifiedEmail(ctx, email)
	switch {
	case err == nil:
		if err := h.checkGoogleUserAllowed(user); err != nil {
			return model.User{}, "", err
		}
		existing, err := ids.ForUser(ctx, user.ID)
		if err != nil {
			return model.User{}, "", fmt.Errorf("list identities: %w", err)
		}
		for _, l := range existing {
			if l.Provider == model.IdentityProviderGoogle {
				return model.User{}, "", errGoogleOtherAccount
			}
		}
		newLink.UserID = user.ID
		if err := ids.Create(ctx, newLink); err != nil {
			return model.User{}, "", fmt.Errorf("link identity: %w", err)
		}
		return user, "linked", nil
	case !errors.Is(err, sql.ErrNoRows):
		return model.User{}, "", fmt.Errorf("find user by email: %w", err)
	}

	taken, err := ids.EmailTaken(ctx, email)
	if err != nil {
		return model.User{}, "", fmt.Errorf("check email: %w", err)
	}
	if taken {
		return model.User{}, "", errGoogleEmailInUse
	}

	username, err := h.googleUsername(ctx, email)
	if err != nil {
		return model.User{}, "", err
	}
	user = model.User{
		ID:        uuid.New(),
		Username:  username,
		Email:     email,
		Name:      strings.TrimSpace(acct.Name),
		LastLogin: &now,
	}
	if err := users.Create(ctx, user); err != nil {
		return model.User{}, "", fmt.Errorf("create user: %w", err)
	}
	if err := users.SetVerifiedEmail(ctx, user.ID, email, now); err != nil {
		return model.User{}, "", fmt.Errorf("verify email: %w", err)
	}
	user.EmailVerifiedAt = &now
	newLink.UserID = user.ID
	if err := ids.Create(ctx, newLink); err != nil {
		// The user exists with a verified email, so the next sign-in links it.
		return model.User{}, "", fmt.Errorf("link identity: %w", err)
	}
	h.metrics.registrationsTotal.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "success")))
	return user, "created", nil
}

func (h *Handler) checkGoogleUserAllowed(user model.User) error {
	if user.Blocked || h.demoLoginBlocked(user.Username) {
		return errGoogleBlocked
	}
	return nil
}

var usernameUnsafe = regexp.MustCompile(`[^a-z0-9._-]+`)

// googleUsername picks a free username from the email's local part
// ("budi.santoso"), adding a number when it's taken. It never picks the
// configured admin or demo username: the admin name is given the admin group
// when that group is empty.
func (h *Handler) googleUsername(ctx context.Context, email string) (string, error) {
	local, _, _ := strings.Cut(email, "@")
	base := strings.Trim(usernameUnsafe.ReplaceAllString(strings.ToLower(local), ""), ".-_")
	if len(base) > 24 {
		base = base[:24]
	}
	if base == "" {
		base = "user"
	}
	reserved := map[string]bool{
		strings.ToLower(h.config.RBAC.AdminUsername): true,
		strings.ToLower(h.config.DemoMode.Username):  true,
	}
	candidate := base
	for range 10 {
		if !reserved[candidate] {
			u, err := h.storage.UserRepo().FindByUsername(ctx, candidate)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && u.ID == uuid.Nil) {
				return candidate, nil
			}
			if err != nil {
				return "", fmt.Errorf("check username: %w", err)
			}
		}
		n, err := rand.Int(rand.Reader, big.NewInt(9000))
		if err != nil {
			return "", err
		}
		candidate = fmt.Sprintf("%s%d", base, 1000+n.Int64())
	}
	return "", errors.New("no free username")
}

// googleFail sends the browser back to the login page with an error code.
func (h *Handler) googleFail(w http.ResponseWriter, r *http.Request, next, code, metricResult string) {
	h.metrics.googleLogins.Add(r.Context(), 1, metric.WithAttributes(attribute.String("result", metricResult)))
	http.Redirect(w, r, loginPageURL(next, url.Values{"google_error": {code}}), http.StatusFound)
}

func loginPageURL(next string, extra url.Values) string {
	q := url.Values{}
	if next != "" {
		q.Set("next", next)
	}
	for k, v := range extra {
		q[k] = v
	}
	if len(q) == 0 {
		return "/login"
	}
	return "/login?" + q.Encode()
}

// The state sent to Google is a random value plus the page to return to. It
// is checked against the encrypted state cookie, so it can't be swapped.
func newGoogleState(next string) (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString([]byte(next)), nil
}

func nextFromGoogleState(state string) string {
	_, enc, ok := strings.Cut(state, ".")
	if !ok {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return ""
	}
	return safeNextPath(string(b))
}

// safeNextPath matches the frontend's safeNext: only a same-site absolute
// path ("/x", not "//host" or "/\host"), so ?next= is no open redirect.
func safeNextPath(raw string) string {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/\\") {
		return ""
	}
	for _, c := range raw {
		if c < 0x20 || c == 0x7f {
			return ""
		}
	}
	return raw
}

package handler

import (
	"context"

	"github.com/all-in-one/internal/authnz/repository"
	"github.com/all-in-one/internal/config"
	"github.com/all-in-one/internal/email"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
)

// AccessResolver is the contract this package depends on for RBAC info in
// /users/me. Declared here (rather than importing internal/rbac/service
// directly) so *rbac/service.Resolver can satisfy it structurally without
// authnz ever importing anything from internal/rbac — the dependency runs
// the other way (server.go wires a concrete resolver in via
// SetAccessResolver after both services are constructed).
type AccessResolver interface {
	EffectiveFeatures(ctx context.Context, userID uuid.UUID) (isAdmin bool, groupID uuid.UUID, groupName string, featureKeys []string, err error)
}

type Handler struct {
	storage repository.Storage
	config  config.Config
	metrics *handlerMetrics

	accessResolver AccessResolver

	mailer *email.Mailer
	apps   AppDirectory
	// async runs background work; tests swap it for a synchronous call.
	async func(func())
	// google is nil unless Google login is configured.
	google *googleLogin
}

func NewHandler(storage repository.Storage, config config.Config) *Handler {
	h := &Handler{
		storage: storage,
		config:  config,
		metrics: newHandlerMetrics(),
		async:   func(f func()) { go f() },
	}
	h.google = h.newGoogleLogin()
	return h
}

// SetAccessResolver wires in the RBAC resolver used by GetCurrentUser to
// populate is_admin/group/features on /users/me. Called once from
// cmd/all-in-one/server/server.go after both services are constructed —
// left nil (and defensively handled) in any test that doesn't set it.
func (h *Handler) SetAccessResolver(resolver AccessResolver) {
	h.accessResolver = resolver
}

func (h *Handler) RegisterPublicRoutes(router *mux.Router) {
	// POST /users (sign-up) is rate-limited by the ratelimit app-feature via
	// the auth.signup.ip target — this subrouter already carries rlMw
	// (publicRoutes in server.go). See docs/adr/RATE_LIMITING_ADR.md.
	router.HandleFunc("/users", h.RegisterUser).Methods("POST")
	router.HandleFunc("/sessions", h.CreateSession).Methods("POST")
	router.HandleFunc("/sessions/refresh", h.RefreshToken).Methods("POST")
	router.HandleFunc("/sessions/verify", h.VerifySession).Methods("GET")
	router.HandleFunc("/sessions/2fa/verify", h.VerifyTOTP).Methods("POST")
	router.HandleFunc("/sessions/2fa/recovery", h.VerifyRecoveryCode).Methods("POST")
	// Rate-limited per IP by the auth.password.forgot target.
	router.HandleFunc("/auth/password/forgot", h.ForgotPassword).Methods("POST")
	router.HandleFunc("/auth/email/verify", h.VerifyEmail).Methods("POST")
	// Google login (browser redirects, not JSON); 404 when not configured.
	router.HandleFunc("/auth/google/start", h.GoogleStart).Methods("GET")
	router.HandleFunc("/auth/google/callback", h.GoogleCallback).Methods("GET")
}

func (h *Handler) RegisterAuthenticatedRoutes(router *mux.Router) {
	router.HandleFunc("/users/me", h.GetCurrentUser).Methods("GET")
	router.HandleFunc("/users/reset_password", h.ResetPasswordUser).Methods("POST")
	router.HandleFunc("/users/2fa/setup", h.SetupTOTP).Methods("POST")
	router.HandleFunc("/users/2fa/verify-setup", h.VerifyTOTPSetup).Methods("POST")
	router.HandleFunc("/users/2fa", h.DisableTOTP).Methods("DELETE")
	router.HandleFunc("/users/2fa/status", h.GetTOTPStatus).Methods("GET")
	router.HandleFunc("/users/2fa/recovery-codes/regenerate", h.RegenerateRecoveryCodes).Methods("POST")
	router.HandleFunc("/users/password/set", h.SetPassword).Methods("POST")
	router.HandleFunc("/users/me/email", h.UpdateMyEmail).Methods("PUT")
	router.HandleFunc("/users/me/email-prompt/snooze", h.SnoozeEmailPrompt).Methods("POST")

	router.HandleFunc("/sessions", h.DeleteSession).Methods("DELETE")
}

package config

import (
	"encoding/hex"
	"fmt"
	"log"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type Config struct {
	Server    ServerConfig    `mapstructure:"server"`
	Storage   StorageConfig   `mapstructure:"storage"`
	Logging   LoggingConfig   `mapstructure:"log"`
	Http      HTTPConfig      `mapstructure:"http"`
	Auth      Auth            `mapstructure:"auth"`
	Shortener ShortenerConfig `mapstructure:"shortener"`
	RBAC      RBACConfig      `mapstructure:"rbac"`
	RateLimit RateLimitConfig `mapstructure:"ratelimit"`
	Telemetry TelemetryConfig `mapstructure:"telemetry"`
	DemoMode  DemoModeConfig  `mapstructure:"demo_mode"`
	Email     EmailConfig     `mapstructure:"email"`
}

// EmailConfig is how aio sends account email: verification links and
// temporary passwords (docs/rfc/RFC-003-password-reset-by-email.md). Off by
// default; with it off, password recovery goes through the admin only.
type EmailConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// From is the sender, e.g. "All-in-one <noreply@mail.example.com>".
	From string     `mapstructure:"from"`
	SMTP SMTPConfig `mapstructure:"smtp"`
}

// SMTPConfig uses STARTTLS on port 587, or implicit TLS on port 465.
type SMTPConfig struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
}

// DemoModeConfig gates the shared demo account. When Enabled, the landing and
// login pages advertise the credentials (served via GET /api/v1/config) so
// visitors can try the app without signing up. It also doubles as an abuse
// guard rail: setting Enabled=false hides the credentials and blocks the demo
// user from logging in or renewing sessions. The flag never provisions the
// account — that is created out of band.
type DemoModeConfig struct {
	Enabled  bool   `mapstructure:"enabled"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
}

type TelemetryConfig struct {
	Enabled        bool          `mapstructure:"enabled"`
	ServiceName    string        `mapstructure:"service_name"`
	ServiceVersion string        `mapstructure:"service_version"`
	Environment    string        `mapstructure:"environment"`
	OTLPEndpoint   string        `mapstructure:"otlp_endpoint"`
	OTLPInsecure   bool          `mapstructure:"otlp_insecure"`
	SampleRatio    float64       `mapstructure:"sample_ratio"`
	MetricInterval time.Duration `mapstructure:"metric_interval"`
}

type ShortenerConfig struct {
	CodeLength       int                `mapstructure:"code_length"`
	MaxCreateRetries int                `mapstructure:"max_create_retries"`
	URL              ShortenerURLConfig `mapstructure:"url"`
}

type ShortenerURLConfig struct {
	MaxLength      int      `mapstructure:"max_length"`
	AllowedSchemes []string `mapstructure:"allowed_schemes"`
	BlockedHosts   []string `mapstructure:"blocked_hosts"`
}

type ServerConfig struct {
	Port           string   `mapstructure:"port"`
	AllowedOrigins []string `mapstructure:"allowed_origins"`
	SwaggerEnabled bool     `mapstructure:"swagger_enabled"`
	// PublicURL is aio's base URL as users see it, used in links sent by
	// email. Defaults to auth.oidc.issuer.
	PublicURL string `mapstructure:"public_url"`
}

type StorageConfig struct {
	Type     string         `mapstructure:"type"`     // "memory" | "sqlite" | "postgres"
	Memory   MemoryConfig   `mapstructure:"memory"`   // used for memory storage
	SQLite   SQLiteConfig   `mapstructure:"sqlite"`   // used for sqlite storage
	Postgres PostgresConfig `mapstructure:"postgres"` // used for postgres storage
}

type MemoryConfig struct{}

type SQLiteConfig struct {
	DBPath string `mapstructure:"db_path"`
}

type PostgresConfig struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	DBName   string `mapstructure:"dbname"`
	SSLMode  string `mapstructure:"sslmode"` // disable | require | verify-full
}

func (c PostgresConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		c.Host, c.Port, c.User, c.Password, c.DBName, c.SSLMode,
	)
}

type LoggingConfig struct {
	Level string `mapstructure:"level"` // e.g., "info", "debug"
}

type HTTPConfig struct {
	Timeout time.Duration `mapstructure:"timeout"`
}

type Auth struct {
	JWTSecret         string     `mapstructure:"jwt_secret"`
	DirectAuthEnabled bool       `mapstructure:"direct_auth_enabled"`
	SecureCookie      bool       `mapstructure:"secure_cookie"`
	TOTPEncryptionKey string     `mapstructure:"totp_encryption_key"`
	OIDC              OIDCConfig `mapstructure:"oidc"`
	// SupportEmail is shown to users who have no email on their account, so
	// they can ask the admin to reset their password.
	SupportEmail string `mapstructure:"support_email"`
	// Google turns on "Continue with Google" on the login and signup pages.
	Google GoogleLoginConfig `mapstructure:"google"`
}

// GoogleLoginConfig is a Google Cloud OAuth client (type "Web application")
// whose authorized redirect URI is <public url>/api/v1/auth/google/callback.
// Google login is on when both the client ID and secret are set.
type GoogleLoginConfig struct {
	ClientID     string `mapstructure:"client_id"`
	ClientSecret string `mapstructure:"client_secret"`
}

func (g GoogleLoginConfig) Enabled() bool {
	return g.ClientID != "" && g.ClientSecret != ""
}

// GoogleRedirectURL is where Google sends the browser back after sign-in.
func (c Config) GoogleRedirectURL() string {
	return c.PublicBaseURL() + "/api/v1/auth/google/callback"
}

// OIDCConfig configures aio as an OpenID Connect provider for other apps
// (docs/rfc/RFC-001-central-user-management.md, Option A).
type OIDCConfig struct {
	// Enabled mounts the provider endpoints. Off by default.
	Enabled bool `mapstructure:"enabled"`
	// Issuer is aio's public base URL as seen by browsers and apps, e.g.
	// https://auth.example.com. It is embedded in every ID token and must
	// match exactly what clients are configured with.
	Issuer string `mapstructure:"issuer"`
	// AuthRequestTTL bounds how long a login may take between an app's
	// redirect and the user finishing aio's login page.
	AuthRequestTTL time.Duration `mapstructure:"auth_request_ttl"`
	// AccessTokenLifetime applies to access tokens used at the userinfo endpoint.
	AccessTokenLifetime time.Duration `mapstructure:"access_token_lifetime"`
	// IDTokenLifetime applies to ID tokens; apps only use them at login.
	IDTokenLifetime time.Duration `mapstructure:"id_token_lifetime"`
}

type RBACConfig struct {
	// AdminUsername identifies the user Bootstrap assigns to the admin group
	// whenever the admin group is empty (fresh install, or recovery from a
	// hypothetical lockout). See docs/adr/ACCESS_MANAGEMENT_ADR.md ADR-004.
	AdminUsername string `mapstructure:"admin_username"`
	// DirectAuthIsAdmin controls the RBAC treatment of the x-direct-auth-username
	// dev bypass (config.Auth.DirectAuthEnabled): that path already forgoes
	// authentication entirely, so by default it is also treated as a superuser.
	DirectAuthIsAdmin bool `mapstructure:"direct_auth_is_admin"`
}

// RateLimitConfig holds the internal/ratelimit app-feature's boot-time
// operational knobs. Per-target limits live in the DB (ADR-001 of
// docs/adr/RATE_LIMITING_ADR.md) — this is only the master switch and the
// settings that apply platform-wide.
type RateLimitConfig struct {
	// Enabled is the master kill switch; read once at boot (ADR-008).
	Enabled bool `mapstructure:"enabled"`
	// CacheRefreshInterval is how often the in-memory rule cache is
	// refreshed from the DB as a backstop (writes also trigger an
	// immediate reload — ADR-008).
	CacheRefreshInterval time.Duration `mapstructure:"cache_refresh_interval"`
	// CleanupInterval is how often expired daily-quota counter rows are
	// pruned (see CounterRetentionDays).
	CleanupInterval time.Duration `mapstructure:"cleanup_interval"`
	// CounterRetentionDays is how many days of daily-quota counter rows to
	// keep before the cleanup ticker prunes them.
	CounterRetentionDays int `mapstructure:"counter_retention_days"`
	// Timezone is the timezone daily-quota calendar-day buckets are
	// computed in (ADR-006). Defaults to UTC.
	Timezone string `mapstructure:"timezone"`
	// TrustProxyHeaders controls whether client IP is resolved from
	// X-Forwarded-For/X-Real-IP (true) or r.RemoteAddr (false). Defaults to
	// false since trusting these headers without a sanitizing edge proxy is
	// spoofable (ADR-009).
	TrustProxyHeaders bool `mapstructure:"trust_proxy_headers"`
	// External gates the external rate-limit service (the /check endpoint and
	// app-token auth). Distinct from Enabled: Enabled is the platform-wide kill
	// switch, External toggles only the cross-app API.
	External ExternalConfig `mapstructure:"external"`
}

// ExternalConfig holds the master switch and token-cache setting for the
// external rate-limit service (aio answering /check for other apps).
type ExternalConfig struct {
	// Enabled gates the /check endpoint and app-token auth. Defaults to false
	// so the external API is an explicit opt-in, separate from ratelimit.enabled.
	Enabled bool `mapstructure:"enabled"`
	// TokenCacheTTL bounds how long a verified token is cached in memory before
	// re-reading the DB. Since revocation is enforced at the SQL level, this
	// bounds how long a revoked token keeps working; 0 disables the cache.
	TokenCacheTTL time.Duration `mapstructure:"token_cache_ttl"`
}

func Load() (*Config, error) {
	viper.SetConfigName("config")
	viper.SetConfigType("yml")
	viper.AddConfigPath(".")
	viper.AddConfigPath("./config")

	// Set default values
	viper.SetDefault("server.port", ":8080")
	viper.SetDefault("server.allowed_origins", []string{"*"})
	viper.SetDefault("server.swagger_enabled", false)
	viper.SetDefault("storage.type", "memory")
	viper.SetDefault("storage.postgres.host", "localhost")
	viper.SetDefault("storage.postgres.port", 5432)
	viper.SetDefault("storage.postgres.sslmode", "disable")
	viper.SetDefault("log.level", "debug")
	viper.SetDefault("http.timeout", 30)
	viper.SetDefault("shortener.code_length", 7)
	viper.SetDefault("shortener.max_create_retries", 5)
	viper.SetDefault("shortener.url.max_length", 8192)
	viper.SetDefault("shortener.url.allowed_schemes", []string{"http", "https"})
	viper.SetDefault("shortener.url.blocked_hosts", []string{})
	viper.SetDefault("rbac.admin_username", "admin")
	viper.SetDefault("rbac.direct_auth_is_admin", true)
	viper.SetDefault("ratelimit.enabled", true)
	viper.SetDefault("ratelimit.cache_refresh_interval", 30*time.Second)
	viper.SetDefault("ratelimit.cleanup_interval", time.Hour)
	viper.SetDefault("ratelimit.counter_retention_days", 3)
	viper.SetDefault("ratelimit.timezone", "UTC")
	viper.SetDefault("ratelimit.trust_proxy_headers", false)
	viper.SetDefault("ratelimit.external.enabled", false)
	viper.SetDefault("ratelimit.external.token_cache_ttl", 60*time.Second)
	viper.SetDefault("telemetry.enabled", false)
	viper.SetDefault("telemetry.service_name", "all-in-one")
	viper.SetDefault("telemetry.service_version", "1.0.0")
	viper.SetDefault("telemetry.environment", "local")
	viper.SetDefault("telemetry.otlp_endpoint", "localhost:4318")
	viper.SetDefault("telemetry.otlp_insecure", true)
	viper.SetDefault("telemetry.sample_ratio", 1.0)
	viper.SetDefault("telemetry.metric_interval", 15*time.Second)
	viper.SetDefault("auth.oidc.enabled", false)
	viper.SetDefault("auth.oidc.issuer", "")
	viper.SetDefault("auth.oidc.auth_request_ttl", 10*time.Minute)
	viper.SetDefault("auth.oidc.access_token_lifetime", 15*time.Minute)
	viper.SetDefault("auth.oidc.id_token_lifetime", 5*time.Minute)
	viper.SetDefault("demo_mode.enabled", false)
	viper.SetDefault("demo_mode.username", "demo")
	viper.SetDefault("email.enabled", false)
	viper.SetDefault("email.smtp.host", "smtp-relay.brevo.com")
	viper.SetDefault("email.smtp.port", 587)

	// Enable environment variable support
	// Viper maps nested keys to env vars by replacing dots with underscores and
	// uppercasing, then prepends the prefix. e.g. auth.jwt_secret → ALLINONE_AUTH_JWT_SECRET.
	viper.SetEnvPrefix("ALLINONE")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	// Explicitly bind env vars for keys that contain underscores — viper's AutomaticEnv
	// cannot reliably reverse-map env vars to nested config keys when both dots and
	// underscores are present (ambiguous after the dot→underscore replacement).
	viper.BindEnv("auth.jwt_secret", "ALLINONE_AUTH_JWT_SECRET")
	viper.BindEnv("auth.totp_encryption_key", "ALLINONE_AUTH_TOTP_ENCRYPTION_KEY")
	viper.BindEnv("auth.direct_auth_enabled", "ALLINONE_AUTH_DIRECT_AUTH_ENABLED")
	viper.BindEnv("auth.secure_cookie", "ALLINONE_AUTH_SECURE_COOKIE")
	viper.BindEnv("auth.oidc.enabled", "ALLINONE_AUTH_OIDC_ENABLED")
	viper.BindEnv("auth.oidc.issuer", "ALLINONE_AUTH_OIDC_ISSUER")
	viper.BindEnv("auth.oidc.auth_request_ttl", "ALLINONE_AUTH_OIDC_AUTH_REQUEST_TTL")
	viper.BindEnv("auth.oidc.access_token_lifetime", "ALLINONE_AUTH_OIDC_ACCESS_TOKEN_LIFETIME")
	viper.BindEnv("auth.oidc.id_token_lifetime", "ALLINONE_AUTH_OIDC_ID_TOKEN_LIFETIME")
	viper.BindEnv("storage.sqlite.db_path", "ALLINONE_STORAGE_SQLITE_DB_PATH")
	viper.BindEnv("storage.postgres.host", "ALLINONE_STORAGE_POSTGRES_HOST")
	viper.BindEnv("storage.postgres.port", "ALLINONE_STORAGE_POSTGRES_PORT")
	viper.BindEnv("storage.postgres.user", "ALLINONE_STORAGE_POSTGRES_USER")
	viper.BindEnv("storage.postgres.password", "ALLINONE_STORAGE_POSTGRES_PASSWORD")
	viper.BindEnv("storage.postgres.dbname", "ALLINONE_STORAGE_POSTGRES_DBNAME")
	viper.BindEnv("storage.postgres.sslmode", "ALLINONE_STORAGE_POSTGRES_SSLMODE")
	viper.BindEnv("rbac.admin_username", "ALLINONE_RBAC_ADMIN_USERNAME")
	viper.BindEnv("rbac.direct_auth_is_admin", "ALLINONE_RBAC_DIRECT_AUTH_IS_ADMIN")
	viper.BindEnv("ratelimit.enabled", "ALLINONE_RATELIMIT_ENABLED")
	viper.BindEnv("ratelimit.cache_refresh_interval", "ALLINONE_RATELIMIT_CACHE_REFRESH_INTERVAL")
	viper.BindEnv("ratelimit.cleanup_interval", "ALLINONE_RATELIMIT_CLEANUP_INTERVAL")
	viper.BindEnv("ratelimit.counter_retention_days", "ALLINONE_RATELIMIT_COUNTER_RETENTION_DAYS")
	viper.BindEnv("ratelimit.timezone", "ALLINONE_RATELIMIT_TIMEZONE")
	viper.BindEnv("ratelimit.trust_proxy_headers", "ALLINONE_RATELIMIT_TRUST_PROXY_HEADERS")
	viper.BindEnv("ratelimit.external.enabled", "ALLINONE_RATELIMIT_EXTERNAL_ENABLED")
	viper.BindEnv("ratelimit.external.token_cache_ttl", "ALLINONE_RATELIMIT_EXTERNAL_TOKEN_CACHE_TTL")
	viper.BindEnv("telemetry.enabled", "ALLINONE_TELEMETRY_ENABLED")
	viper.BindEnv("telemetry.service_name", "ALLINONE_TELEMETRY_SERVICE_NAME")
	viper.BindEnv("telemetry.service_version", "ALLINONE_TELEMETRY_SERVICE_VERSION")
	viper.BindEnv("telemetry.environment", "ALLINONE_TELEMETRY_ENVIRONMENT")
	viper.BindEnv("telemetry.otlp_endpoint", "ALLINONE_TELEMETRY_OTLP_ENDPOINT")
	viper.BindEnv("telemetry.otlp_insecure", "ALLINONE_TELEMETRY_OTLP_INSECURE")
	viper.BindEnv("telemetry.sample_ratio", "ALLINONE_TELEMETRY_SAMPLE_RATIO")
	viper.BindEnv("telemetry.metric_interval", "ALLINONE_TELEMETRY_METRIC_INTERVAL")
	viper.BindEnv("demo_mode.enabled", "ALLINONE_DEMO_MODE_ENABLED")
	viper.BindEnv("demo_mode.username", "ALLINONE_DEMO_MODE_USERNAME")
	viper.BindEnv("demo_mode.password", "ALLINONE_DEMO_MODE_PASSWORD")
	viper.BindEnv("server.public_url", "ALLINONE_SERVER_PUBLIC_URL")
	viper.BindEnv("auth.support_email", "ALLINONE_AUTH_SUPPORT_EMAIL")
	viper.BindEnv("auth.google.client_id", "ALLINONE_AUTH_GOOGLE_CLIENT_ID")
	viper.BindEnv("auth.google.client_secret", "ALLINONE_AUTH_GOOGLE_CLIENT_SECRET")
	viper.BindEnv("email.enabled", "ALLINONE_EMAIL_ENABLED")
	viper.BindEnv("email.from", "ALLINONE_EMAIL_FROM")
	viper.BindEnv("email.smtp.host", "ALLINONE_EMAIL_SMTP_HOST")
	viper.BindEnv("email.smtp.port", "ALLINONE_EMAIL_SMTP_PORT")
	viper.BindEnv("email.smtp.username", "ALLINONE_EMAIL_SMTP_USERNAME")
	viper.BindEnv("email.smtp.password", "ALLINONE_EMAIL_SMTP_PASSWORD")

	// Try to read config file (it's okay if it doesn't exist)
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			log.Println("No config file found, using defaults and environment variables")
		} else {
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
	}

	// make sure jwt_secret is set
	if !viper.IsSet("auth.jwt_secret") {
		return nil, fmt.Errorf("missing required configuration: auth.jwt_secret")
	}

	if !viper.IsSet("auth.totp_encryption_key") {
		return nil, fmt.Errorf("missing required configuration: auth.totp_encryption_key (32-byte hex-encoded key for 2FA secret encryption)")
	}

	totpKey := viper.GetString("auth.totp_encryption_key")
	keyBytes, err := hex.DecodeString(totpKey)
	if err != nil || len(keyBytes) != 32 {
		return nil, fmt.Errorf("auth.totp_encryption_key must be a valid 64-character hex string (32 bytes)")
	}

	var config Config
	if err := viper.Unmarshal(&config); err != nil {
		return nil, fmt.Errorf("error unmarshaling config: %w", err)
	}

	if err := config.Auth.OIDC.validate(); err != nil {
		return nil, err
	}

	if err := config.validateEmail(); err != nil {
		return nil, err
	}

	if err := config.validateGoogle(); err != nil {
		return nil, err
	}

	return &config, nil
}

func (c OIDCConfig) validate() error {
	if !c.Enabled {
		return nil
	}
	u, err := url.Parse(c.Issuer)
	if c.Issuer == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("auth.oidc.issuer must be an absolute http(s) URL when auth.oidc.enabled is true")
	}
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("auth.oidc.issuer must not contain a path (discovery is served at the root)")
	}
	return nil
}

// PublicBaseURL is the base for links aio puts in emails, without a trailing
// slash: server.public_url, else the OIDC issuer.
func (c Config) PublicBaseURL() string {
	if c.Server.PublicURL != "" {
		return strings.TrimRight(c.Server.PublicURL, "/")
	}
	return strings.TrimRight(c.Auth.OIDC.Issuer, "/")
}

func (c Config) validateEmail() error {
	if c.Auth.SupportEmail != "" {
		if _, err := mail.ParseAddress(c.Auth.SupportEmail); err != nil {
			return fmt.Errorf("auth.support_email is not a valid email address")
		}
	}
	if !c.Email.Enabled {
		return nil
	}
	if _, err := mail.ParseAddress(c.Email.From); err != nil {
		return fmt.Errorf("email.from must be an email address (e.g. \"All-in-one <me@example.com>\") when email.enabled is true")
	}
	if c.Email.SMTP.Host == "" || c.Email.SMTP.Port <= 0 {
		return fmt.Errorf("email.smtp.host and email.smtp.port are required when email.enabled is true")
	}
	u, err := url.Parse(c.PublicBaseURL())
	if c.PublicBaseURL() == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("server.public_url (or auth.oidc.issuer) must be an absolute http(s) URL when email.enabled is true; email links point to it")
	}
	return nil
}

func (c Config) validateGoogle() error {
	g := c.Auth.Google
	if (g.ClientID == "") != (g.ClientSecret == "") {
		return fmt.Errorf("auth.google.client_id and auth.google.client_secret must be set together")
	}
	if !g.Enabled() {
		return nil
	}
	u, err := url.Parse(c.PublicBaseURL())
	if c.PublicBaseURL() == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("server.public_url (or auth.oidc.issuer) must be an absolute http(s) URL when Google login is configured; Google redirects back to it")
	}
	return nil
}

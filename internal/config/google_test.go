package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateGoogle(t *testing.T) {
	base := func() Config {
		return Config{
			Server: ServerConfig{PublicURL: "https://aio.example.com/"},
			Auth:   Auth{Google: GoogleLoginConfig{ClientID: "id", ClientSecret: "secret"}},
		}
	}
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"configured", func(*Config) {}, ""},
		{"off", func(c *Config) { c.Auth.Google = GoogleLoginConfig{} }, ""},
		{"off needs no public url", func(c *Config) { c.Auth.Google = GoogleLoginConfig{}; c.Server.PublicURL = "" }, ""},
		{"id without secret", func(c *Config) { c.Auth.Google.ClientSecret = "" }, "set together"},
		{"secret without id", func(c *Config) { c.Auth.Google.ClientID = "" }, "set together"},
		{"no public url", func(c *Config) { c.Server.PublicURL = "" }, "server.public_url"},
		{"issuer as base", func(c *Config) { c.Server.PublicURL = ""; c.Auth.OIDC.Issuer = "https://aio.example.com" }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := base()
			tt.mutate(&c)
			err := c.validateGoogle()
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tt.wantErr)
			}
		})
	}
	assert.Equal(t, "https://aio.example.com/api/v1/auth/google/callback", base().GoogleRedirectURL())
}

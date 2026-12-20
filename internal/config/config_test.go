package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cloud Run takes REET_X__Y names; REET_X.Y must keep working for local .env files.
func TestLoadConfigFromEnv(t *testing.T) {
	for k, v := range map[string]string{
		"REET_PRIMARY__ENV": "local", "REET_SERVER__PORT": "8080", "REET_SERVER__READ_TIMEOUT": "30",
		"REET_SERVER__WRITE_TIMEOUT": "30", "REET_SERVER__IDLE_TIMEOUT": "60",
		"REET_SERVER__CORS_ALLOWED_ORIGINS": "https://reet.example, https://admin.reet.example",
		"REET_DATABASE__HOST":               "10.0.0.3", "REET_DATABASE.PORT": "5432", "REET_DATABASE__USER": "reet",
		"REET_DATABASE__NAME": "reet", "REET_DATABASE__SSL_MODE": "require", "REET_DATABASE__MAX_OPEN_CONNS": "10",
		"REET_DATABASE__MAX_IDLE_CONNS": "10", "REET_DATABASE__CONN_MAX_LIFETIME": "300", "REET_DATABASE__CONN_MAX_IDLE_TIME": "300",
		"REET_AUTH__SECRET_KEY": "0123456789abcdef0123456789abcdef", "REET_AUTH__ENCRYPTION_KEY": "00000000000000000000000000000000000000000000000000000000000000ff",
		"REET_REDIS__ADDRESS": "10.0.0.4:6379", "REET_INTEGRATION__RESEND_API_KEY": "re_x", "REET_INTEGRATION__EMAIL_FROM": "Reet <orders@reet.example>",
	} {
		t.Setenv(k, v)
	}
	cfg, err := LoadConfig()
	require.NoError(t, err)
	assert.Equal(t, []string{"https://reet.example", "https://admin.reet.example"}, cfg.Server.CORSAllowedOrigins)
	assert.Equal(t, "10.0.0.3", cfg.Database.Host)
	assert.Equal(t, 5432, cfg.Database.Port, "dotted names still work")
	assert.Equal(t, "10.0.0.4:6379", cfg.Redis.Address)
}

package config_test

import (
	"testing"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/config"
	"github.com/stretchr/testify/require"
)

func setRequired(t *testing.T) {
	t.Setenv("OWNER_PASSWORD", "p")
	t.Setenv("SESSION_SECRET", "s")
	t.Setenv("OPENAI_API_KEY", "k")
}

func TestLoadRequiresSecrets(t *testing.T) {
	setRequired(t)
	t.Setenv("OWNER_PASSWORD", "")
	_, err := config.Load()
	require.ErrorContains(t, err, "OWNER_PASSWORD")
}

func TestLoadDefaults(t *testing.T) {
	setRequired(t)
	t.Setenv("PORT", "")
	t.Setenv("ADDR", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("COOKIE_SECURE", "")
	t.Setenv("GLOBAL_DAILY_LIMIT", "")
	t.Setenv("GUEST_DAILY_LIMIT", "")
	t.Setenv("OPENAI_MODEL", "")
	c, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, ":8080", c.Addr)
	require.Equal(t, "postgres://localhost:5432/linkedin_post_agent?sslmode=disable", c.DatabaseURL)
	require.Equal(t, 300, c.GlobalDailyLimit)
	require.Equal(t, 20, c.GuestDailyLimit)
	require.True(t, c.CookieSecure)
	require.Equal(t, "onboarding@resend.dev", c.MailFrom)
	require.Equal(t, "gpt-5.4-mini", c.OpenAIModel)
	require.Equal(t, "k", c.OpenAIAPIKey)
}

func TestLoadPortFromRailway(t *testing.T) {
	setRequired(t)
	t.Setenv("ADDR", "")
	t.Setenv("PORT", "9999")
	c, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, ":9999", c.Addr)
}

func TestLoadOverrides(t *testing.T) {
	setRequired(t)
	t.Setenv("COOKIE_SECURE", "false")
	t.Setenv("GLOBAL_DAILY_LIMIT", "5")
	c, err := config.Load()
	require.NoError(t, err)
	require.False(t, c.CookieSecure)
	require.Equal(t, 5, c.GlobalDailyLimit)
}

func TestLoadRejectsBadNumber(t *testing.T) {
	setRequired(t)
	t.Setenv("GUEST_DAILY_LIMIT", "abc")
	_, err := config.Load()
	require.ErrorContains(t, err, "GUEST_DAILY_LIMIT")
}

func TestLoadRequiresOpenAIKey(t *testing.T) {
	setRequired(t)
	t.Setenv("OPENAI_API_KEY", "")
	_, err := config.Load()
	require.ErrorContains(t, err, "OPENAI_API_KEY")
}

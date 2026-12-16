package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr             string
	DatabaseURL      string
	OpenAIAPIKey     string
	OpenAIModel      string
	OwnerPassword    string
	SessionSecret    string
	ResendAPIKey     string
	OwnerEmail       string
	MailFrom         string
	AppBaseURL       string
	GlobalDailyLimit int
	GuestDailyLimit  int
	CookieSecure     bool
	ChromePath       string
}

func Load() (Config, error) {
	c := Config{
		Addr:          env("ADDR", ""),
		DatabaseURL:   env("DATABASE_URL", "postgres://localhost:5432/linkedin_post_agent?sslmode=disable"),
		OpenAIAPIKey:  os.Getenv("OPENAI_API_KEY"),
		OpenAIModel:   env("OPENAI_MODEL", "gpt-5.4-mini"),
		OwnerPassword: os.Getenv("OWNER_PASSWORD"),
		SessionSecret: os.Getenv("SESSION_SECRET"),
		ResendAPIKey:  os.Getenv("RESEND_API_KEY"),
		OwnerEmail:    os.Getenv("OWNER_EMAIL"),
		ChromePath:    os.Getenv("CHROME_PATH"),
		MailFrom:      env("MAIL_FROM", "onboarding@resend.dev"),
		AppBaseURL:    env("APP_BASE_URL", "http://localhost:5173"),
		CookieSecure:  os.Getenv("COOKIE_SECURE") != "false",
	}
	if c.Addr == "" {
		if port := os.Getenv("PORT"); port != "" {
			c.Addr = ":" + port
		} else {
			c.Addr = ":8080"
		}
	}

	var missing []string
	for name, v := range map[string]string{
		"OPENAI_API_KEY": c.OpenAIAPIKey,
		"OWNER_PASSWORD": c.OwnerPassword,
		"SESSION_SECRET": c.SessionSecret,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing required env: %s", strings.Join(missing, ", "))
	}

	var err error
	if c.GlobalDailyLimit, err = envInt("GLOBAL_DAILY_LIMIT", 300); err != nil {
		return Config{}, err
	}
	if c.GuestDailyLimit, err = envInt("GUEST_DAILY_LIMIT", 20); err != nil {
		return Config{}, err
	}
	return c, nil
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envInt(name string, def int) (int, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", name, err)
	}
	return n, nil
}

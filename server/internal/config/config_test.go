package config

import (
	"log/slog"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"DATABASE_URL": "postgres://db/tk"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" || c.OrgName != "Tokenkitty" || c.ReportingTZ != "UTC" || c.LogLevel != slog.LevelInfo || c.InsecureDev || c.BaseURL != "" || c.RawRetentionDays != 90 {
		t.Errorf("defaults = %+v", c)
	}
}

func TestLoadValues(t *testing.T) {
	c, err := Load(env(map[string]string{
		"DATABASE_URL":                  "postgres://db/tk",
		"TOKENKITTY_LISTEN_ADDR":        "127.0.0.1:9000",
		"TOKENKITTY_ORG_NAME":           "Acme",
		"TOKENKITTY_REPORTING_TZ":       "Africa/Addis_Ababa",
		"TOKENKITTY_LOG_LEVEL":          "debug",
		"TOKENKITTY_ADMIN_EMAIL":        " Admin@Example.com ",
		"TOKENKITTY_ADMIN_PASSWORD":     " spaces are kept ",
		"TOKENKITTY_BASE_URL":           "https://tokenkitty.example.com/",
		"TOKENKITTY_INSECURE_DEV":       "1",
		"TOKENKITTY_RAW_RETENTION_DAYS": "180",
		"TOKENKITTY_OIDC_ISSUER":        "https://example.okta.com",
		"TOKENKITTY_OIDC_CLIENT_ID":     "tokenkitty",
		"TOKENKITTY_OIDC_CLIENT_SECRET": "s3cret",
		"TOKENKITTY_OIDC_NAME":          "Okta",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != "127.0.0.1:9000" || c.OrgName != "Acme" || c.ReportingTZ != "Africa/Addis_Ababa" || c.LogLevel != slog.LevelDebug ||
		c.AdminEmail != "admin@example.com" || c.AdminPassword != " spaces are kept " ||
		c.BaseURL != "https://tokenkitty.example.com" || !c.InsecureDev || c.RawRetentionDays != 180 {
		t.Errorf("config = %+v", c)
	}
	if c.OIDCIssuer != "https://example.okta.com" || c.OIDCClientID != "tokenkitty" || c.OIDCClientSecret != "s3cret" || c.OIDCName != "Okta" ||
		c.OIDCRedirectURL() != "https://tokenkitty.example.com/api/v1/auth/oidc/callback" {
		t.Errorf("oidc config = %+v", c)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"missing database", map[string]string{}, []string{"DATABASE_URL"}},
		{"bad zone", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_REPORTING_TZ": "Mars/Olympus"}, []string{"TOKENKITTY_REPORTING_TZ"}},
		{"local zone", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_REPORTING_TZ": "Local"}, []string{"TOKENKITTY_REPORTING_TZ"}},
		{"bad level", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_LOG_LEVEL": "loud"}, []string{"TOKENKITTY_LOG_LEVEL"}},
		{"long org name", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_ORG_NAME": strings.Repeat("a", 201)}, []string{"TOKENKITTY_ORG_NAME"}},
		{"admin email only", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_ADMIN_EMAIL": "a@example.com"}, []string{"TOKENKITTY_ADMIN_PASSWORD"}},
		{"admin password only", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_ADMIN_PASSWORD": "long enough pass"}, []string{"TOKENKITTY_ADMIN_EMAIL"}},
		{"bad admin email", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_ADMIN_EMAIL": "admin", "TOKENKITTY_ADMIN_PASSWORD": "long enough pass"}, []string{"TOKENKITTY_ADMIN_EMAIL"}},
		{"short admin password", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_ADMIN_EMAIL": "a@example.com", "TOKENKITTY_ADMIN_PASSWORD": "short"}, []string{"TOKENKITTY_ADMIN_PASSWORD", "12"}},
		{"short secret key", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_SECRET_KEY": "too-short"}, []string{"TOKENKITTY_SECRET_KEY", "32"}},
		{"smtp without port", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_SMTP_ADDR": "smtp.example.com", "TOKENKITTY_SMTP_FROM": "a@example.com"}, []string{"TOKENKITTY_SMTP_ADDR"}},
		{"smtp without from", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_SMTP_ADDR": "smtp.example.com:587"}, []string{"TOKENKITTY_SMTP_FROM"}},
		{"base url without scheme", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_BASE_URL": "tokenkitty.example.com"}, []string{"TOKENKITTY_BASE_URL"}},
		{"base url with query", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_BASE_URL": "https://tk.example.com/?a=1"}, []string{"TOKENKITTY_BASE_URL"}},
		{"base url with password", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_BASE_URL": "https://u:p@tk.example.com"}, []string{"TOKENKITTY_BASE_URL"}},
		{"retention too short", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_RAW_RETENTION_DAYS": "7"}, []string{"TOKENKITTY_RAW_RETENTION_DAYS"}},
		{"retention not a number", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_RAW_RETENTION_DAYS": "90d"}, []string{"TOKENKITTY_RAW_RETENTION_DAYS"}},
		{"bad insecure flag", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_INSECURE_DEV": "yes please"}, []string{"TOKENKITTY_INSECURE_DEV"}},
		{"oidc issuer only", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_BASE_URL": "https://tk.example.com", "TOKENKITTY_OIDC_ISSUER": "https://idp.example.com"}, []string{"TOKENKITTY_OIDC_CLIENT_ID"}},
		{"oidc client only", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_BASE_URL": "https://tk.example.com", "TOKENKITTY_OIDC_CLIENT_ID": "c"}, []string{"TOKENKITTY_OIDC_ISSUER"}},
		{"oidc issuer over http", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_BASE_URL": "https://tk.example.com", "TOKENKITTY_OIDC_ISSUER": "http://idp.example.com", "TOKENKITTY_OIDC_CLIENT_ID": "c"}, []string{"TOKENKITTY_OIDC_ISSUER", "https"}},
		{"oidc without base url", map[string]string{"DATABASE_URL": "x", "TOKENKITTY_OIDC_ISSUER": "https://idp.example.com", "TOKENKITTY_OIDC_CLIENT_ID": "c"}, []string{"TOKENKITTY_BASE_URL"}},
		{"several at once", map[string]string{"TOKENKITTY_LOG_LEVEL": "loud"}, []string{"DATABASE_URL", "TOKENKITTY_LOG_LEVEL"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(env(tt.env))
			if err == nil {
				t.Fatal("Load accepted bad config")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %s", err, w)
				}
			}
		})
	}
}

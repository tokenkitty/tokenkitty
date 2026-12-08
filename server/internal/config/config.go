// Package config reads the server's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // IANA zone names work in minimal container images too

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
)

// Config holds the server settings.
type Config struct {
	// DatabaseURL is the Postgres connection string (DATABASE_URL). Required.
	DatabaseURL string
	// ListenAddr is where the HTTP server listens (TOKENKITTY_LISTEN_ADDR, default ":8080").
	ListenAddr string
	// OrgName names the organization created on first run (TOKENKITTY_ORG_NAME, default "Tokenkitty").
	OrgName string
	// ReportingTZ is the organization's reporting time zone on first run
	// (TOKENKITTY_REPORTING_TZ, an IANA name, default "UTC").
	ReportingTZ string
	// LogLevel is debug, info, warn or error (TOKENKITTY_LOG_LEVEL, default info).
	LogLevel slog.Level
	// AdminEmail and AdminPassword create the first dashboard admin when no
	// account exists yet (TOKENKITTY_ADMIN_EMAIL, TOKENKITTY_ADMIN_PASSWORD).
	// They are ignored once any account exists. Set both or neither.
	AdminEmail    string
	AdminPassword string
	// SecretKey encrypts integration credentials at rest (TOKENKITTY_SECRET_KEY,
	// at least 32 characters). Without it, integrations cannot be configured.
	SecretKey string
	// SMTP sends alert email (TOKENKITTY_SMTP_ADDR as host:port, STARTTLS when
	// offered; TOKENKITTY_SMTP_USER, TOKENKITTY_SMTP_PASSWORD, TOKENKITTY_SMTP_FROM).
	// Without SMTPAddr, email channels are unavailable.
	SMTPAddr, SMTPUser, SMTPPassword, SMTPFrom string
	// BaseURL is the dashboard's public address, e.g. https://tokenkitty.example.com
	// (TOKENKITTY_BASE_URL). Alerts link to it, and OIDC sign-in needs it.
	BaseURL string
	// RawRetentionDays is how long raw usage events are kept
	// (TOKENKITTY_RAW_RETENTION_DAYS, default 90, 35 to 3650). Daily totals
	// are kept for good.
	RawRetentionDays int
	// InsecureDev serves plain HTTP to other machines (TOKENKITTY_INSECURE_DEV=1).
	// Only for test setups: tokens and passwords would cross the network unencrypted.
	InsecureDev bool
	// OIDC sign-in (D66): the provider's issuer URL (TOKENKITTY_OIDC_ISSUER),
	// the client registered there (TOKENKITTY_OIDC_CLIENT_ID,
	// TOKENKITTY_OIDC_CLIENT_SECRET, empty for a public client) and the name on
	// the sign-in button (TOKENKITTY_OIDC_NAME, default "single sign-on").
	// It needs TOKENKITTY_BASE_URL for the redirect address.
	OIDCIssuer, OIDCClientID, OIDCClientSecret, OIDCName string
}

// Load reads the configuration through getenv (os.Getenv in production).
// It reports every problem at once.
func Load(getenv func(string) string) (Config, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	c := Config{
		DatabaseURL: get("DATABASE_URL", ""),
		ListenAddr:  get("TOKENKITTY_LISTEN_ADDR", ":8080"),
		OrgName:     get("TOKENKITTY_ORG_NAME", "Tokenkitty"),
		ReportingTZ: get("TOKENKITTY_REPORTING_TZ", "UTC"),
		AdminEmail:  strings.ToLower(get("TOKENKITTY_ADMIN_EMAIL", "")),
		// not trimmed: spaces may be part of a password
		AdminPassword: getenv("TOKENKITTY_ADMIN_PASSWORD"),
		SecretKey:     strings.TrimSpace(getenv("TOKENKITTY_SECRET_KEY")),
		SMTPAddr:      get("TOKENKITTY_SMTP_ADDR", ""),
		SMTPUser:      get("TOKENKITTY_SMTP_USER", ""),
		SMTPPassword:  getenv("TOKENKITTY_SMTP_PASSWORD"),
		SMTPFrom:      get("TOKENKITTY_SMTP_FROM", ""),
		BaseURL:       strings.TrimRight(get("TOKENKITTY_BASE_URL", ""), "/"),
		OIDCIssuer:    get("TOKENKITTY_OIDC_ISSUER", ""),
		OIDCClientID:  get("TOKENKITTY_OIDC_CLIENT_ID", ""),
		// not trimmed: a secret is used as given
		OIDCClientSecret: getenv("TOKENKITTY_OIDC_CLIENT_SECRET"),
		OIDCName:         get("TOKENKITTY_OIDC_NAME", "single sign-on"),
	}

	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if _, err := time.LoadLocation(c.ReportingTZ); err != nil || c.ReportingTZ == "Local" {
		errs = append(errs, fmt.Errorf("TOKENKITTY_REPORTING_TZ %q is not an IANA time zone such as Europe/Berlin", c.ReportingTZ))
	}
	if err := c.LogLevel.UnmarshalText([]byte(get("TOKENKITTY_LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("TOKENKITTY_LOG_LEVEL must be debug, info, warn or error"))
	}
	if len(c.OrgName) > 200 {
		errs = append(errs, errors.New("TOKENKITTY_ORG_NAME is longer than 200 characters"))
	}
	switch {
	case (c.AdminEmail == "") != (c.AdminPassword == ""):
		errs = append(errs, errors.New("set both TOKENKITTY_ADMIN_EMAIL and TOKENKITTY_ADMIN_PASSWORD, or neither"))
	case c.AdminEmail != "" && (!strings.Contains(c.AdminEmail, "@") || strings.ContainsAny(c.AdminEmail, " \t\r\n")):
		errs = append(errs, errors.New("TOKENKITTY_ADMIN_EMAIL is not an email address"))
	case c.AdminPassword != "":
		if err := auth.CheckPasswordPolicy(c.AdminPassword); err != nil {
			errs = append(errs, fmt.Errorf("TOKENKITTY_ADMIN_PASSWORD: %w", err))
		}
	}
	if c.SecretKey != "" && len(c.SecretKey) < auth.MinSecretKeyLen {
		errs = append(errs, fmt.Errorf("TOKENKITTY_SECRET_KEY must be at least %d characters (for example: openssl rand -hex 32)", auth.MinSecretKeyLen))
	}
	if c.SMTPAddr != "" {
		if _, port, err := net.SplitHostPort(c.SMTPAddr); err != nil || port == "" {
			errs = append(errs, errors.New("TOKENKITTY_SMTP_ADDR must be host:port, for example smtp.example.com:587"))
		}
		if _, err := mail.ParseAddress(c.SMTPFrom); err != nil {
			errs = append(errs, errors.New("TOKENKITTY_SMTP_FROM must be an email address when TOKENKITTY_SMTP_ADDR is set"))
		}
	}
	// 35 days at least: the importers' first run reads 30 days back, then re-reads 2 more
	c.RawRetentionDays = 90
	if v := get("TOKENKITTY_RAW_RETENTION_DAYS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 35 || n > 3650 {
			errs = append(errs, errors.New("TOKENKITTY_RAW_RETENTION_DAYS must be a number of days from 35 to 3650"))
		} else {
			c.RawRetentionDays = n
		}
	}
	switch v := strings.ToLower(get("TOKENKITTY_INSECURE_DEV", "")); v {
	case "", "0", "false":
	case "1", "true":
		c.InsecureDev = true
	default:
		errs = append(errs, errors.New("TOKENKITTY_INSECURE_DEV must be 1 or 0"))
	}
	if c.BaseURL != "" {
		u, err := url.Parse(c.BaseURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			errs = append(errs, errors.New("TOKENKITTY_BASE_URL must be the dashboard's address, for example https://tokenkitty.example.com"))
		}
	}
	if c.OIDCIssuer != "" || c.OIDCClientID != "" {
		u, err := url.Parse(c.OIDCIssuer)
		switch {
		case c.OIDCIssuer == "" || c.OIDCClientID == "":
			errs = append(errs, errors.New("set both TOKENKITTY_OIDC_ISSUER and TOKENKITTY_OIDC_CLIENT_ID, or neither"))
		case err != nil || u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || !isLoopback(u.Hostname()))):
			errs = append(errs, errors.New("TOKENKITTY_OIDC_ISSUER must be an https URL, for example https://example.okta.com"))
		case c.BaseURL == "":
			errs = append(errs, errors.New("TOKENKITTY_OIDC_ISSUER needs TOKENKITTY_BASE_URL, for the address the provider sends people back to"))
		}
		if len(c.OIDCName) > 40 {
			errs = append(errs, errors.New("TOKENKITTY_OIDC_NAME is longer than 40 characters"))
		}
	}
	return c, errors.Join(errs...)
}

// OIDCRedirectURL is the address to register with the identity provider.
func (c Config) OIDCRedirectURL() string { return c.BaseURL + "/api/v1/auth/oidc/callback" }

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

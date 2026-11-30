// Package config reads the server's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	_ "time/tzdata" // IANA zone names work in minimal container images too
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
	return c, errors.Join(errs...)
}

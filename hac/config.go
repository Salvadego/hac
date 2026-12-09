package hac

import (
	"crypto/tls"
	"net/http"
	"time"
)

type Config struct {
	BaseURL       string
	Username      string
	Password      string
	Timeout       time.Duration
	SkipTLSVerify bool
	UserAgent     string

	// SessionStore, when set, lets Auth.EnsureSession reuse a login across
	// processes instead of logging in on every run.
	SessionStore SessionStore
	// DisableAutoRelogin turns off the single re-login and retry that happens
	// when HAC answers as if the session expired.
	DisableAutoRelogin bool
	// TemplateDir, when set, holds Groovy templates that override the embedded
	// ones by file name (for example config_get.groovy).
	TemplateDir string
}

func (cfg *Config) sanitize() {
	if cfg.BaseURL == "" {
		panic("BaseURL is required")
	}

	cfg.BaseURL = trimSuffixSlash(cfg.BaseURL)
	if cfg.Timeout == 0 {
		cfg.Timeout = time.Minute * 10
	}

	if cfg.UserAgent == "" {
		cfg.UserAgent = "hac-go-client/1.0"
	}

}

func (cfg *Config) newHttpClient() *http.Client {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.SkipTLSVerify,
		},
	}
	return &http.Client{
		Transport: transport,
		Timeout:   cfg.Timeout,
	}
}

func trimSuffixSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		return s[:len(s)-1]
	}
	return s
}

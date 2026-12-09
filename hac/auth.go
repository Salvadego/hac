package hac

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

type AuthService struct {
	client *HACClient
}

func NewAuthService(c *HACClient) *AuthService {
	return &AuthService{client: c}
}

var csrfRe = regexp.MustCompile(`name=["']_csrf["']\s+value=["'](.+?)["']`)

// Login always performs a fresh login and, when a SessionStore is configured,
// stores the new session for later runs.
func (s *AuthService) Login(ctx context.Context) error {
	s.client.loginMutex.Lock()
	defer s.client.loginMutex.Unlock()

	return s.login(ctx)
}

// EnsureSession reuses a stored session when there is one, without any network
// call, and logs in otherwise. A stored session that has expired on the server
// is detected on the first request, which then logs in again and retries.
func (s *AuthService) EnsureSession(ctx context.Context) error {
	store := s.client.sessionStore
	if store == nil {
		return s.Login(ctx)
	}

	session, err := store.Load(s.client.baseURL, s.client.username)
	if err != nil {
		return fmt.Errorf("load stored session: %w", err)
	}
	if session == nil {
		return s.Login(ctx)
	}
	if session.CSRF == "" {
		return s.Login(ctx)
	}

	s.client.loginMutex.Lock()
	defer s.client.loginMutex.Unlock()

	return s.client.restoreSession(session)
}

// ForgetSession drops the in-memory session and deletes the stored one.
func (s *AuthService) ForgetSession() error {
	s.client.loginMutex.Lock()
	defer s.client.loginMutex.Unlock()

	s.client.clearSession()
	s.client.setCSRF("")
	if s.client.sessionStore == nil {
		return nil
	}
	return s.client.sessionStore.Delete(s.client.baseURL, s.client.username)
}

// login does the work of Login. The caller holds loginMutex.
func (s *AuthService) login(ctx context.Context) error {
	s.client.clearSession()
	s.client.setCSRF("")

	csrf, err := s.fetchInitialCSRF(ctx)
	if err != nil {
		return fmt.Errorf("fetch initial csrf: %w", err)
	}

	form := url.Values{}
	form.Set("j_username", s.client.username)
	form.Set("j_password", s.client.password)
	form.Set("_csrf", csrf)
	form.Set("_spring_security_remember_me", "true")

	headers := map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	}
	resp, err := s.client.send(ctx,
		http.MethodPost,
		"j_spring_security_check",
		[]byte(form.Encode()),
		headers,
	)
	if err != nil {
		return fmt.Errorf("login POST failed: %w", err)
	}

	bodyStr, err := readAllBody(resp)
	if err != nil {
		return fmt.Errorf("read login response: %w", err)
	}

	if !validateLoginResponse(bodyStr) {
		resp2, err := s.client.send(ctx, http.MethodGet, "", nil, nil)
		if err != nil {
			return fmt.Errorf("verify login: %w", err)
		}
		bodyStr2, err := readAllBody(resp2)
		if err != nil {
			return fmt.Errorf("read verify response: %w", err)
		}
		if !validateLoginResponse(bodyStr2) {
			return fmt.Errorf("login failed: invalid credentials")
		}
		bodyStr = bodyStr2
	}

	newCsrf, err := extractCSRFFromString(bodyStr)
	if err != nil {
		return fmt.Errorf("post-login csrf: %w", err)
	}
	s.client.setCSRF(newCsrf)

	return s.saveSession()
}

func (s *AuthService) saveSession() error {
	store := s.client.sessionStore
	if store == nil {
		return nil
	}

	session, err := s.client.snapshotSession()
	if err != nil {
		return err
	}
	if err := store.Save(session); err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	return nil
}

func (s *AuthService) fetchInitialCSRF(ctx context.Context) (string, error) {
	resp, err := s.client.send(ctx, http.MethodGet, "", nil, nil)
	if err != nil {
		return "", fmt.Errorf("get login page: %w", err)
	}

	bodyStr, err := readAllBody(resp)
	if err != nil {
		return "", fmt.Errorf("read login page: %w", err)
	}

	if strings.Contains(bodyStr, "503: This service is down for maintenance") ||
		strings.Contains(bodyStr, "SAP Commerce Cloud - Maintenance") {
		return "", fmt.Errorf("service down for maintenance")
	}

	csrf, err := extractCSRFFromString(bodyStr)
	if err != nil {
		return "", err
	}

	s.client.setCSRF(csrf)
	return csrf, nil
}

func extractCSRFFromString(body string) (string, error) {
	m := csrfRe.FindStringSubmatch(body)
	if len(m) < 2 {
		return "", fmt.Errorf("csrf token not found")
	}
	return m[1], nil
}

func validateLoginResponse(body string) bool {
	return strings.Contains(body, "You're")
}

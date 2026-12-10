package hac

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

// requestSizeMax bounds a request body (impex scripts, zip uploads). The body is
// buffered so it can be sent again after a re-login.
const requestSizeMax = 1 << 30

// responseSizeMax bounds a response body (flex results, export pages).
const responseSizeMax = 512 << 20

type HACClient struct {
	baseURL    string
	username   string
	password   string
	userAgent  string
	httpClient *http.Client
	jar        *resettableJar
	// csrf is read by every request and written by logins; use getCSRF/setCSRF.
	csrf      string
	csrfMutex sync.RWMutex
	Timeout   time.Duration

	sessionStore SessionStore
	autoRelogin  bool
	// loginMutex serializes logins, so concurrent requests that all find an expired
	// session do not all log in at once.
	loginMutex sync.Mutex

	Auth      *AuthService
	Flex      *FlexService
	Groovy    *GroovyService
	Impex     *ImpexService
	PKA       *PKAnalyzerService
	Log       *LogService
	Templates *TemplateService

	Properties *PropertyService
	TypeSystem *TypeSystemService
	CronJobs   *CronJobService
	Items      *ItemService
}

func NewClient(cfg *Config) *HACClient {
	cfg.sanitize()

	jar := newResettableJar()

	httpClient := cfg.newHttpClient()
	httpClient.Jar = jar

	client := &HACClient{
		baseURL:    cfg.BaseURL,
		username:   cfg.Username,
		password:   cfg.Password,
		userAgent:  cfg.UserAgent,
		httpClient: httpClient,
		jar:        jar,
		Timeout:    cfg.Timeout,

		sessionStore: cfg.SessionStore,
		autoRelogin:  !cfg.DisableAutoRelogin,
	}

	client.Auth = NewAuthService(client)
	client.Flex = NewFlexService(client)
	client.Groovy = NewGroovyService(client)
	client.Impex = NewImpexService(client)
	client.PKA = NewPKAnalyzerService(client)
	client.Log = NewLogService(client)
	client.Templates = NewTemplateService(client, cfg.TemplateDir)
	client.Properties = NewPropertyService(client)
	client.TypeSystem = NewTypeSystemService(client)
	client.CronJobs = NewCronJobService(client)
	client.Items = NewItemService(client)
	return client
}

// doRequest sends one request to HAC. When the session turns out to be expired
// (see sessionExpired), it logs in again and sends the request exactly once more.
func (c *HACClient) doRequest(
	ctx context.Context,
	method, path string,
	body io.Reader,
	headers map[string]string,
) (*http.Response, error) {
	payload, err := readRequestBody(body)
	if err != nil {
		return nil, err
	}

	csrfSent := c.getCSRF()
	resp, err := c.send(ctx, method, path, payload, headers)
	if err != nil {
		return nil, err
	}
	if !c.autoRelogin {
		return resp, nil
	}
	if !sessionExpired(resp) {
		return resp, nil
	}

	// Drain the first response so its connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, responseSizeMax))
	resp.Body.Close()

	if err := c.relogin(ctx, csrfSent); err != nil {
		return nil, fmt.Errorf("session expired and login again failed: %w", err)
	}
	return c.send(ctx, method, path, payload, headers)
}

// send performs a single HTTP round trip with no retry or login logic.
func (c *HACClient) send(
	ctx context.Context,
	method, path string,
	payload []byte,
	headers map[string]string,
) (*http.Response, error) {
	u, err := url.JoinPath(c.baseURL, path)
	if err != nil {
		return nil, fmt.Errorf("invalid URL path: %w", err)
	}

	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", c.userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if csrf := c.getCSRF(); csrf != "" {
		req.Header.Set("X-CSRF-TOKEN", csrf)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	return resp, nil
}

// relogin logs in again, unless another goroutine already did so while this one
// waited for the lock: then the CSRF token differs from the one that was sent.
func (c *HACClient) relogin(ctx context.Context, csrfSent string) error {
	c.loginMutex.Lock()
	defer c.loginMutex.Unlock()

	if c.getCSRF() != csrfSent {
		return nil
	}
	return c.Auth.login(ctx)
}

// sessionExpired reports whether HAC answered as if the session or the CSRF token
// is no longer valid: 401/403/405, or a redirect that ended on the login page.
// The HTTP client follows redirects, so a redirect shows up as the final URL.
func sessionExpired(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusMethodNotAllowed:
		return true
	}
	if resp.Request == nil {
		return false
	}
	if resp.Request.URL == nil {
		return false
	}
	return strings.HasSuffix(resp.Request.URL.Path, "/login")
}

func readRequestBody(body io.Reader) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	payload, err := io.ReadAll(io.LimitReader(body, requestSizeMax+1))
	if err != nil {
		return nil, fmt.Errorf("read request body: %w", err)
	}
	if len(payload) > requestSizeMax {
		return nil, fmt.Errorf("request body is larger than %d bytes", requestSizeMax)
	}
	return payload, nil
}

func (c *HACClient) clearSession() {
	c.jar.reset()
}

func (c *HACClient) getCSRF() string {
	c.csrfMutex.RLock()
	defer c.csrfMutex.RUnlock()
	return c.csrf
}

func (c *HACClient) setCSRF(csrf string) {
	c.csrfMutex.Lock()
	defer c.csrfMutex.Unlock()
	c.csrf = csrf
}

func readAllBody(resp *http.Response) (string, error) {
	defer resp.Body.Close()

	b, err := io.ReadAll(io.LimitReader(resp.Body, responseSizeMax+1))
	if err != nil {
		return "", err
	}
	if len(b) > responseSizeMax {
		return "", fmt.Errorf("response body is larger than %d bytes", responseSizeMax)
	}
	return string(b), nil
}

func applyDefaults[T any](q T) T {
	rv := reflect.ValueOf(&q).Elem()
	rt := rv.Type()

	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		d := f.Tag.Get("default")
		if d == "" {
			continue
		}
		v := rv.Field(i)
		if !v.IsZero() {
			continue
		}

		switch v.Kind() {
		case reflect.String:
			v.SetString(d)
		case reflect.Int, reflect.Int64:
			n, _ := strconv.Atoi(d)
			v.SetInt(int64(n))
		case reflect.Bool:
			b, _ := strconv.ParseBool(d)
			v.SetBool(b)
		}
	}
	return q
}

func (c *HACClient) buildForm(v any) url.Values {
	form := url.Values{}

	rv := reflect.ValueOf(v)
	rt := reflect.TypeOf(v)

	if rt.Kind() != reflect.Struct {
		panic("buildForm expects struct")
	}

	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		tag := f.Tag.Get("form")
		if tag == "" {
			continue
		}

		keepZero := false
		name := tag

		if strings.Contains(tag, ",") {
			parts := strings.Split(tag, ",")
			name = parts[0]
			for _, p := range parts[1:] {
				if p == "keepzero" {
					keepZero = true
				}
			}
		}

		val := rv.Field(i)

		if val.IsZero() && !keepZero {
			continue
		}

		switch val.Kind() {
		case reflect.Bool:
			form.Set(name, strconv.FormatBool(val.Bool()))
		case reflect.Int, reflect.Int64:
			form.Set(name, fmt.Sprintf("%d", val.Int()))
		case reflect.String:
			form.Set(name, val.String())
		}
	}

	return form
}

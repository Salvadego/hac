package hac

// These tests run the client against fakeHAC, an in-process server that behaves
// like HAC where it matters for sessions: a CSRF token on the login page, a
// JSESSIONID cookie after j_spring_security_check, and a redirect to /login when
// the session is unknown. The server can forget all sessions on demand, which is
// how expiry is simulated.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type fakeHAC struct {
	server     *httptest.Server
	password   string
	loginCount atomic.Int32

	mutex    sync.Mutex
	sessions map[string]string // session id -> csrf token
	sequence int
	// scriptResult is returned as executionResult by /console/scripting/execute.
	scriptResult string
	lastScript   string
	lastCommit   string
	// mux lets a test add handlers for more endpoints.
	mux *http.ServeMux
}

func newFakeHAC(t *testing.T) *fakeHAC {
	t.Helper()

	fake := &fakeHAC{password: "nimda", sessions: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", fake.handleHome)
	mux.HandleFunc("/login", fake.handleLoginPage)
	mux.HandleFunc("/j_spring_security_check", fake.handleLogin)
	mux.HandleFunc("/console/scripting/execute", fake.handleScript)
	fake.mux = mux
	fake.server = httptest.NewServer(mux)
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeHAC) expireAll() {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.sessions = map[string]string{}
}

func (f *fakeHAC) csrfFor(r *http.Request) (string, bool) {
	cookie, err := r.Cookie("JSESSIONID")
	if err != nil {
		return "", false
	}
	f.mutex.Lock()
	defer f.mutex.Unlock()
	csrf, ok := f.sessions[cookie.Value]
	return csrf, ok
}

func (f *fakeHAC) handleHome(w http.ResponseWriter, r *http.Request) {
	csrf, ok := f.csrfFor(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	fmt.Fprintf(w, `<p>You're logged in</p><input name="_csrf" value="%s"/>`, csrf)
}

func (f *fakeHAC) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, `<form><input name="_csrf" value="login-csrf"/></form>`)
}

func (f *fakeHAC) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.Form.Get("j_password") != f.password {
		http.Redirect(w, r, "/login?login_error=1", http.StatusFound)
		return
	}

	f.loginCount.Add(1)
	f.mutex.Lock()
	f.sequence++
	sessionID := fmt.Sprintf("session-%d", f.sequence)
	f.sessions[sessionID] = fmt.Sprintf("csrf-%d", f.sequence)
	f.mutex.Unlock()

	http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: sessionID, Path: "/"})
	http.Redirect(w, r, "/", http.StatusFound)
}

func (f *fakeHAC) handleScript(w http.ResponseWriter, r *http.Request) {
	csrf, ok := f.csrfFor(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if r.Header.Get("X-CSRF-TOKEN") != csrf {
		http.Error(w, "bad csrf", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	f.mutex.Lock()
	f.lastScript = r.Form.Get("script")
	f.lastCommit = r.Form.Get("commit")
	result := f.scriptResult
	f.mutex.Unlock()

	_ = json.NewEncoder(w).Encode(map[string]string{
		"executionResult": result,
		"outputText":      "",
		"stacktraceText":  "",
	})
}

func newTestClient(fake *fakeHAC, store SessionStore, password string) *HACClient {
	return NewClient(&Config{
		BaseURL:            fake.server.URL,
		Username:           "admin",
		Password:           password,
		Timeout:            0,
		SkipTLSVerify:      false,
		SessionStore:       store,
		DisableAutoRelogin: false,
	})
}

func runScript(t *testing.T, client *HACClient) {
	t.Helper()
	resp, err := client.Groovy.Execute(context.Background(), GroovyRequest{
		Script:     "return 1",
		ScriptType: ScriptGroovy,
		Commit:     false,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if err := resp.Err(); err != nil {
		t.Fatalf("script error: %v", err)
	}
}

func TestLoginStoresSessionFilePrivately(t *testing.T) {
	fake := newFakeHAC(t)
	store := NewFileSessionStore(t.TempDir())
	client := newTestClient(fake, store, "nimda")

	if err := client.Auth.Login(context.Background()); err != nil {
		t.Fatalf("login: %v", err)
	}

	files, err := filepath.Glob(filepath.Join(store.Dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("want 1 session file, got %d", len(files))
	}
	info, err := os.Stat(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("session file mode is %v, want 0600", info.Mode().Perm())
	}

	session, err := store.Load(fake.server.URL, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if session == nil {
		t.Fatal("stored session not found")
	}
	if session.CSRF != "csrf-1" {
		t.Fatalf("stored csrf is %q, want csrf-1", session.CSRF)
	}
}

func TestEnsureSessionReusesStoredSessionAcrossClients(t *testing.T) {
	fake := newFakeHAC(t)
	store := NewFileSessionStore(t.TempDir())

	first := newTestClient(fake, store, "nimda")
	if err := first.Auth.EnsureSession(context.Background()); err != nil {
		t.Fatalf("first ensure: %v", err)
	}
	runScript(t, first)

	// A second client stands in for the next CLI process.
	second := newTestClient(fake, store, "nimda")
	if err := second.Auth.EnsureSession(context.Background()); err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	runScript(t, second)

	if got := fake.loginCount.Load(); got != 1 {
		t.Fatalf("logins = %d, want 1 (the second client must reuse the session)", got)
	}
}

func TestExpiredSessionLogsInAgainOnce(t *testing.T) {
	fake := newFakeHAC(t)
	store := NewFileSessionStore(t.TempDir())
	client := newTestClient(fake, store, "nimda")

	if err := client.Auth.EnsureSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake.expireAll()
	runScript(t, client)

	if got := fake.loginCount.Load(); got != 2 {
		t.Fatalf("logins = %d, want 2", got)
	}
	session, err := store.Load(fake.server.URL, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if session.CSRF != "csrf-2" {
		t.Fatalf("stored csrf is %q after re-login, want csrf-2", session.CSRF)
	}
}

func TestNoLoginAtAllStillWorks(t *testing.T) {
	fake := newFakeHAC(t)
	client := newTestClient(fake, nil, "nimda")

	runScript(t, client)

	if got := fake.loginCount.Load(); got != 1 {
		t.Fatalf("logins = %d, want 1", got)
	}
}

func TestConcurrentExpiryLogsInOnce(t *testing.T) {
	fake := newFakeHAC(t)
	client := newTestClient(fake, nil, "nimda")
	if err := client.Auth.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake.expireAll()

	const workerCount = 8
	var group sync.WaitGroup
	for worker := 0; worker < workerCount; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			runScript(t, client)
		}()
	}
	group.Wait()

	// One initial login plus exactly one re-login shared by all workers.
	if got := fake.loginCount.Load(); got != 2 {
		t.Fatalf("logins = %d, want 2", got)
	}
}

func TestWrongPasswordFailsWithoutLooping(t *testing.T) {
	fake := newFakeHAC(t)
	client := newTestClient(fake, nil, "wrong")

	_, err := client.Groovy.Execute(context.Background(), GroovyRequest{Script: "return 1"})
	if err == nil {
		t.Fatal("want an error with a wrong password")
	}
	if !strings.Contains(err.Error(), "login") {
		t.Fatalf("error should mention the login: %v", err)
	}
	if got := fake.loginCount.Load(); got != 0 {
		t.Fatalf("logins = %d, want 0", got)
	}
}

func TestForgetSessionDeletesStoredSession(t *testing.T) {
	fake := newFakeHAC(t)
	store := NewFileSessionStore(t.TempDir())
	client := newTestClient(fake, store, "nimda")
	if err := client.Auth.Login(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := client.Auth.ForgetSession(); err != nil {
		t.Fatal(err)
	}
	session, err := store.Load(fake.server.URL, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if session != nil {
		t.Fatal("session still stored after ForgetSession")
	}
}

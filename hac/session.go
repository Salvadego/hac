package hac

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Session is the state needed to reuse a HAC login across processes: the cookies
// (JSESSIONID, ROUTE, ...) and the CSRF token that goes with them.
type Session struct {
	BaseURL  string          `json:"baseURL"`
	Username string          `json:"username"`
	CSRF     string          `json:"csrf"`
	Cookies  []SessionCookie `json:"cookies"`
	SavedAt  time.Time       `json:"savedAt"`
}

type SessionCookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// SessionStore persists sessions between runs. Load returns (nil, nil) when
// there is nothing usable stored, so a miss is not an error.
type SessionStore interface {
	Load(baseURL, username string) (*Session, error)
	Save(session *Session) error
	Delete(baseURL, username string) error
}

// sessionAgeMax bounds how old a stored session may be before it is ignored.
// HAC sessions usually expire much sooner when idle; an expired one only costs
// a single extra request, because the client logs in again and retries.
const sessionAgeMax = 12 * time.Hour

// sessionFileSizeMax bounds what Load will read, so a corrupt or hostile file
// cannot make the client allocate without limit.
const sessionFileSizeMax = 64 * 1024

// FileSessionStore keeps one JSON file per (base URL, username) in Dir.
// Files are written with 0600 permissions because they hold live session cookies.
type FileSessionStore struct {
	Dir string
}

func NewFileSessionStore(dir string) *FileSessionStore {
	if dir == "" {
		panic("hac: FileSessionStore needs a directory")
	}
	return &FileSessionStore{Dir: dir}
}

func (s *FileSessionStore) path(baseURL, username string) string {
	sum := sha256.Sum256([]byte(baseURL + "\x00" + username))
	return filepath.Join(s.Dir, hex.EncodeToString(sum[:8])+".json")
}

func (s *FileSessionStore) Load(baseURL, username string) (*Session, error) {
	path := s.path(baseURL, username)

	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stat session file: %w", err)
	}
	if info.Size() > sessionFileSizeMax {
		return nil, fmt.Errorf("session file %s is %d bytes, more than %d", path, info.Size(),
			sessionFileSizeMax)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read session file: %w", err)
	}

	var session Session
	if err := json.Unmarshal(data, &session); err != nil {
		// A corrupt file is treated as a miss: the next login overwrites it.
		return nil, nil
	}
	if session.BaseURL != baseURL || session.Username != username {
		return nil, nil
	}
	if time.Since(session.SavedAt) > sessionAgeMax {
		return nil, nil
	}
	return &session, nil
}

func (s *FileSessionStore) Save(session *Session) error {
	if session == nil {
		panic("hac: Save called with a nil session")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("create session dir: %w", err)
	}

	data, err := json.Marshal(session)
	if err != nil {
		return fmt.Errorf("encode session: %w", err)
	}

	// Write to a temporary file and rename, so a concurrent reader never sees a
	// half-written session.
	target := s.path(session.BaseURL, session.Username)
	temp, err := os.CreateTemp(s.Dir, ".session-*")
	if err != nil {
		return fmt.Errorf("create temp session file: %w", err)
	}
	defer os.Remove(temp.Name())

	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return fmt.Errorf("chmod session file: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write session file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close session file: %w", err)
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return fmt.Errorf("store session file: %w", err)
	}
	return nil
}

func (s *FileSessionStore) Delete(baseURL, username string) error {
	err := os.Remove(s.path(baseURL, username))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete session file: %w", err)
	}
	return nil
}

// snapshotSession captures the client's current cookies and CSRF token.
func (c *HACClient) snapshotSession() (*Session, error) {
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}

	cookies := c.jar.Cookies(base)
	session := &Session{
		BaseURL:  c.baseURL,
		Username: c.username,
		CSRF:     c.getCSRF(),
		Cookies:  make([]SessionCookie, 0, len(cookies)),
		SavedAt:  time.Now(),
	}
	for _, cookie := range cookies {
		session.Cookies = append(session.Cookies, SessionCookie{Name: cookie.Name,
			Value: cookie.Value})
	}
	return session, nil
}

// restoreSession loads cookies and the CSRF token into a fresh cookie jar.
func (c *HACClient) restoreSession(session *Session) error {
	if session.BaseURL != c.baseURL {
		panic("hac: restoring a session that belongs to another base URL")
	}

	base, err := url.Parse(c.baseURL)
	if err != nil {
		return fmt.Errorf("parse base URL: %w", err)
	}

	c.clearSession()
	cookies := make([]*http.Cookie, 0, len(session.Cookies))
	for _, cookie := range session.Cookies {
		// The jar only hands back name and value, so the original path is lost.
		// "/" makes the cookie apply to every HAC page under the host.
		cookies = append(cookies, &http.Cookie{Name: cookie.Name, Value: cookie.Value,
			Path: "/"})
	}
	c.jar.SetCookies(base, cookies)
	c.setCSRF(session.CSRF)
	return nil
}

// Package profile reads HyCLI's config file (~/.config/hycli/config.yaml) and
// turns a named client entry into a ready-to-use hac.Config. It is the single
// place that knows the file's layout, so HyCLI, hac.nvim and other tools do not
// each parse it on their own.
package profile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Salvadego/hac/hac"
	"gopkg.in/yaml.v3"
)

// configFileSizeMax bounds the config file Load reads.
const configFileSizeMax = 1 << 20

// passwordCommandTimeout bounds how long a passwordCmd may run.
const passwordCommandTimeout = 30 * time.Second

// File mirrors config.yaml. Unknown keys are kept by HyCLI and ignored here.
type File struct {
	DefaultClient string            `yaml:"defaultClient"`
	DirSet        DirSet            `yaml:"dirSet"`
	Clients       map[string]Client `yaml:"clients"`
}

type DirSet struct {
	Config string `yaml:"config"`
	Data   string `yaml:"data"`
	State  string `yaml:"state"`
}

// Client is one entry under `clients:`.
type Client struct {
	Address  string `yaml:"address"`
	User     string `yaml:"user"`
	Password string `yaml:"password,omitempty"`
	// PasswordCmd runs through `sh -c` and its trimmed stdout is the password,
	// e.g. "pass show hac/prod" or "secret-tool lookup hac prod". It wins over Password.
	PasswordCmd string `yaml:"passwordCmd,omitempty"`
	// Timeout is a Go duration such as "5m". Empty means the library default.
	Timeout string `yaml:"timeout,omitempty"`
	// SkipTLSVerify defaults to true when absent, matching HyCLI's historic
	// --skip-verify default. Set it to false for servers with a valid certificate.
	SkipTLSVerify *bool `yaml:"skipTLSVerify,omitempty"`
	// Production marks a client as production (true) or not (false). When absent,
	// LooksLikeProduction guesses from the name and address.
	Production *bool `yaml:"production,omitempty"`
}

// productionHints are the substrings that make a client look like production
// when its config does not say: CCv2 production environments are "p1"
// (e.g. api.xyz-p1-public.model-t.cc.commerce.ondemand.com).
var productionHints = []string{"prd", "prod", "-p1-"}

// LooksLikeProduction tells callers to ask before changing anything on the
// server. The client's production setting wins; otherwise the name and address
// are checked for productionHints, ignoring case.
func (p *Profile) LooksLikeProduction() bool {
	if p.Client.Production != nil {
		return *p.Client.Production
	}
	haystack := strings.ToLower(p.Name + " " + p.Client.Address)
	for _, hint := range productionHints {
		if strings.Contains(haystack, hint) {
			return true
		}
	}
	return false
}

// Profile is a resolved client: its name, its entry and the directories to use.
type Profile struct {
	Name   string
	Client Client
	DirSet DirSet
}

// DefaultPath returns $XDG_CONFIG_HOME/hycli/config.yaml, falling back to
// ~/.config/hycli/config.yaml.
func DefaultPath() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "hycli", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(home, ".config", "hycli", "config.yaml"), nil
}

// Load reads and parses a config file. An empty path means DefaultPath.
func Load(path string) (*File, error) {
	if path == "" {
		defaultPath, err := DefaultPath()
		if err != nil {
			return nil, err
		}
		path = defaultPath
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("hycli config: %w", err)
	}
	if info.Size() > configFileSizeMax {
		return nil, fmt.Errorf("hycli config %s is larger than %d bytes", path, configFileSizeMax)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read hycli config: %w", err)
	}

	var file File
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse hycli config %s: %w", path, err)
	}
	if err := file.fillDirSet(); err != nil {
		return nil, err
	}
	return &file, nil
}

func (f *File) fillDirSet() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find home directory: %w", err)
	}
	if f.DirSet.Config == "" {
		f.DirSet.Config = filepath.Join(home, ".config", "hycli")
	}
	if f.DirSet.Data == "" {
		f.DirSet.Data = filepath.Join(home, ".local", "share", "hycli")
	}
	if f.DirSet.State == "" {
		f.DirSet.State = filepath.Join(home, ".local", "state", "hycli")
	}
	return nil
}

// Names returns the configured client names, sorted.
func (f *File) Names() []string {
	names := make([]string, 0, len(f.Clients))
	for name := range f.Clients {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Profile returns the named client. An empty name means defaultClient.
func (f *File) Profile(name string) (*Profile, error) {
	if name == "" {
		name = f.DefaultClient
	}
	if name == "" {
		return nil, errors.New("no client given and no defaultClient set in the hycli config")
	}

	client, ok := f.Clients[name]
	if !ok {
		return nil, fmt.Errorf("client %q not found in the hycli config", name)
	}
	if client.Address == "" {
		return nil, fmt.Errorf("client %q has no address", name)
	}
	return &Profile{Name: name, Client: client, DirSet: f.DirSet}, nil
}

// SessionDir is where sessions for every client are stored.
func (p *Profile) SessionDir() string {
	return filepath.Join(p.DirSet.State, "sessions")
}

// TemplateDir is where users put Groovy templates that override embedded ones.
func (p *Profile) TemplateDir() string {
	return filepath.Join(p.DirSet.Data, "templates")
}

// Config builds the hac.Config for this profile, resolving passwordCmd and
// enabling the file session store and the template override directory.
func (p *Profile) Config(ctx context.Context) (*hac.Config, error) {
	password, err := p.password(ctx)
	if err != nil {
		return nil, err
	}

	var timeout time.Duration
	if p.Client.Timeout != "" {
		timeout, err = time.ParseDuration(p.Client.Timeout)
		if err != nil {
			return nil, fmt.Errorf("client %q: invalid timeout %q: %w", p.Name, p.Client.Timeout,
				err)
		}
		if timeout <= 0 {
			return nil, fmt.Errorf("client %q: timeout must be positive", p.Name)
		}
	}

	skipTLSVerify := true
	if p.Client.SkipTLSVerify != nil {
		skipTLSVerify = *p.Client.SkipTLSVerify
	}

	return &hac.Config{
		BaseURL:            p.Client.Address,
		Username:           p.Client.User,
		Password:           password,
		Timeout:            timeout,
		SkipTLSVerify:      skipTLSVerify,
		SessionStore:       hac.NewFileSessionStore(p.SessionDir()),
		DisableAutoRelogin: false,
		TemplateDir:        p.TemplateDir(),
	}, nil
}

// NewClient is Config followed by hac.NewClient.
func (p *Profile) NewClient(ctx context.Context) (*hac.HACClient, error) {
	cfg, err := p.Config(ctx)
	if err != nil {
		return nil, err
	}
	return hac.NewClient(cfg), nil
}

func (p *Profile) password(ctx context.Context) (string, error) {
	if p.Client.PasswordCmd == "" {
		return p.Client.Password, nil
	}

	ctx, cancel := context.WithTimeout(ctx, passwordCommandTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "sh", "-c", p.Client.PasswordCmd)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("client %q: passwordCmd failed: %w: %s", p.Name, err,
			strings.TrimSpace(stderr.String()))
	}

	password := strings.TrimRight(stdout.String(), "\r\n")
	if password == "" {
		return "", fmt.Errorf("client %q: passwordCmd printed nothing", p.Name)
	}
	return password, nil
}

// Environment variables HyCLI sets before it runs a plugin.
const (
	EnvConfigHome   = "HYCLI_CONFIG_HOME"
	EnvClientName   = "HYCLI_CLIENT_NAME"
	EnvClientURL    = "HYCLI_CLIENT_URL"
	EnvClientUser   = "HYCLI_CLIENT_USER"
	EnvClientSecret = "HYCLI_CLIENT_PASSWORD"
)

// FromEnvironment resolves the client HyCLI selected for this run: the client
// named in HYCLI_CLIENT_NAME (or defaultClient) from the config in
// HYCLI_CONFIG_HOME (or the default path). When there is no config file but
// HYCLI_CLIENT_URL is set, the profile is built from the HYCLI_CLIENT_*
// variables alone, so older launchers and third-party wrappers keep working.
func FromEnvironment() (*Profile, error) {
	path := ""
	if home := os.Getenv(EnvConfigHome); home != "" {
		path = filepath.Join(home, "config.yaml")
	}

	file, err := Load(path)
	if err == nil {
		return file.Profile(os.Getenv(EnvClientName))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	address := os.Getenv(EnvClientURL)
	if address == "" {
		return nil, fmt.Errorf("no hycli config found and %s is not set: run `hycli config add`",
			EnvClientURL)
	}
	fallback := &File{}
	if err := fallback.fillDirSet(); err != nil {
		return nil, err
	}
	name := os.Getenv(EnvClientName)
	if name == "" {
		name = "environment"
	}
	return &Profile{
		Name: name,
		Client: Client{
			Address:  address,
			User:     os.Getenv(EnvClientUser),
			Password: os.Getenv(EnvClientSecret),
		},
		DirSet: fallback.DirSet,
	}, nil
}

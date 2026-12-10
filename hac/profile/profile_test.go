package profile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sampleConfig = `defaultClient: Local
dirSet:
    config: /cfg
    data: /data
    state: /state
clients:
    Local:
        address: https://localhost:9002
        user: admin
        password: nimda
    Vault:
        address: https://example.invalid/hac
        user: me
        password: ignored-because-passwordCmd-wins
        passwordCmd: printf 'from-command\n'
        timeout: 90s
        skipTLSVerify: false
    Broken:
        address: https://example.invalid
        user: me
        passwordCmd: exit 3
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaultClientResolvesWithHistoricDefaults(t *testing.T) {
	file, err := Load(writeConfig(t, sampleConfig))
	if err != nil {
		t.Fatal(err)
	}

	profile, err := file.Profile("")
	if err != nil {
		t.Fatal(err)
	}
	if profile.Name != "Local" {
		t.Fatalf("name = %q", profile.Name)
	}

	cfg, err := profile.Config(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Password != "nimda" {
		t.Fatalf("password not taken from config")
	}
	if !cfg.SkipTLSVerify {
		t.Fatal("skipTLSVerify should default to true")
	}
	if cfg.SessionStore == nil {
		t.Fatal("session store missing")
	}
	if profile.SessionDir() != "/state/sessions" {
		t.Fatalf("session dir = %q", profile.SessionDir())
	}
	if cfg.TemplateDir != "/data/templates" {
		t.Fatalf("template dir = %q", cfg.TemplateDir)
	}
}

func TestPasswordCmdTimeoutAndTLS(t *testing.T) {
	file, err := Load(writeConfig(t, sampleConfig))
	if err != nil {
		t.Fatal(err)
	}
	profile, err := file.Profile("Vault")
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := profile.Config(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Password != "from-command" {
		t.Fatalf("password = %q, want from-command", cfg.Password)
	}
	if cfg.Timeout != 90*time.Second {
		t.Fatalf("timeout = %v", cfg.Timeout)
	}
	if cfg.SkipTLSVerify {
		t.Fatal("explicit skipTLSVerify: false was ignored")
	}
}

func TestFailingPasswordCmdIsAnError(t *testing.T) {
	file, err := Load(writeConfig(t, sampleConfig))
	if err != nil {
		t.Fatal(err)
	}
	profile, err := file.Profile("Broken")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profile.Config(context.Background()); err == nil {
		t.Fatal("want an error from a failing passwordCmd")
	}
}

func TestUnknownClientAndNames(t *testing.T) {
	file, err := Load(writeConfig(t, sampleConfig))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Profile("Nope"); err == nil {
		t.Fatal("want an error for an unknown client")
	}
	if got := strings.Join(file.Names(), ","); got != "Broken,Local,Vault" {
		t.Fatalf("names = %s", got)
	}
}

func TestFromEnvironmentPicksNamedClient(t *testing.T) {
	path := writeConfig(t, sampleConfig)
	t.Setenv(EnvConfigHome, filepath.Dir(path))
	t.Setenv(EnvClientName, "Vault")

	profile, err := FromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	if profile.Name != "Vault" {
		t.Fatalf("name = %q", profile.Name)
	}
}

func TestFromEnvironmentFallsBackToVariables(t *testing.T) {
	t.Setenv(EnvConfigHome, t.TempDir())
	t.Setenv(EnvClientName, "")
	t.Setenv(EnvClientURL, "https://localhost:9002")
	t.Setenv(EnvClientUser, "admin")
	t.Setenv(EnvClientSecret, "nimda")

	profile, err := FromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	if profile.Client.Address != "https://localhost:9002" {
		t.Fatalf("address = %q", profile.Client.Address)
	}
	if profile.Client.Password != "nimda" {
		t.Fatal("password not taken from the environment")
	}
}

func TestFromEnvironmentWithNothingIsAnError(t *testing.T) {
	t.Setenv(EnvConfigHome, t.TempDir())
	t.Setenv(EnvClientURL, "")
	if _, err := FromEnvironment(); err == nil {
		t.Fatal("want an error with no config and no variables")
	}
}

func TestLooksLikeProduction(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name, address string
		production    *bool
		want          bool
	}{
		{"Local", "https://localhost:9002", nil, false},
		{"ShopPRD", "https://example.invalid", nil, true},
		{"Shop", "https://api.cxyz-shop1-p1-public.model-t.cc.commerce.ondemand.com", nil, true},
		{"Shop", "https://api.cxyz-shop1-s1-public.model-t.cc.commerce.ondemand.com", nil, false},
		{"prod-like-name", "https://x", &no, false},
		{"Shop", "https://x", &yes, true},
	}
	for _, c := range cases {
		p := &Profile{Name: c.name, Client: Client{Address: c.address, Production: c.production}}
		if got := p.LooksLikeProduction(); got != c.want {
			t.Errorf("%s %s production=%v: got %v", c.name, c.address, c.production, got)
		}
	}
}

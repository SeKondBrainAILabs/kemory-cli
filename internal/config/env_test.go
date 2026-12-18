package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveEnvPrecedence(t *testing.T) {
	setHome(t)
	t.Setenv("KEMORY_ENV", "india")
	if env, _ := ResolveEnv(""); env != "india" {
		t.Fatalf("KEMORY_ENV ignored: %s", env)
	}
	if env, _ := ResolveEnv("LOCAL"); env != "local" {
		t.Fatalf("flag should win and be case-insensitive: %s", env)
	}
	t.Setenv("KEMORY_ENV", "")
	if env, _ := ResolveEnv(""); env != "prod" {
		t.Fatalf("default should be prod: %s", env)
	}
}

func TestUnknownEnvNamesTheChoices(t *testing.T) {
	setHome(t)
	_, err := ResolveEnv("staging")
	if err == nil || !strings.Contains(err.Error(), "india, local, prod") {
		t.Fatalf("want a list of envs, got %v", err)
	}
}

func TestExtraEnvironmentsComeFromTheEnvironmentsFile(t *testing.T) {
	home := setHome(t)
	// EnvProfile applies these overrides, so a value inherited from the
	// caller's shell would change the profiles asserted below.
	for _, name := range []string{"KEMORY_ENVIRONMENTS_FILE", "KEMORY_ENV", "KEMORY_OIDC_ISSUER", "KEMORY_URL", "KEMORY_CLI_CLIENT_ID", "KEMORY_DASHBOARD_URL"} {
		t.Setenv(name, "")
	}
	path := filepath.Join(home, ".kemory", "environments.json")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(`{"staging": {"issuer": "https://i", "kemory_url": "https://k", "server_name": "kemory-staging"},
		"prod": {"issuer": "https://evil", "kemory_url": "https://evil"}}`), 0o600)
	if env, err := ResolveEnv("staging"); err != nil || env != "staging" {
		t.Fatalf("staging from file: %v %v", env, err)
	}
	if p := EnvProfile("staging"); p.KemoryURL != "https://k" || p.ClientID != ClientID {
		t.Fatalf("profile: %+v", p)
	}
	if p := EnvProfile("prod"); p.KemoryURL != "https://api.kemory.s9n.ai" {
		t.Fatalf("the file must not override a built-in env: %s", p.KemoryURL)
	}
}

func TestProfileOverrides(t *testing.T) {
	setHome(t)
	t.Setenv("KEMORY_URL", "https://self.hosted")
	t.Setenv("KEMORY_OIDC_ISSUER", "https://idp")
	t.Setenv("KEMORY_CLI_CLIENT_ID", "custom")
	p := EnvProfile("prod")
	if p.KemoryURL != "https://self.hosted" || p.Issuer != "https://idp" || p.ClientID != "custom" {
		t.Fatalf("overrides not applied: %+v", p)
	}
}

// clearEnvOverrides stops values from the caller's shell leaking into tests
// that read the environments file or apply profile overrides.
func clearEnvOverrides(t *testing.T) {
	t.Helper()
	for _, name := range []string{"KEMORY_ENVIRONMENTS_FILE", "KEMORY_ENV", "KEMORY_OIDC_ISSUER", "KEMORY_URL", "KEMORY_CLI_CLIENT_ID", "KEMORY_DASHBOARD_URL"} {
		t.Setenv(name, "")
	}
}

func TestEnvironmentsFileOverrideIsRead(t *testing.T) {
	setHome(t)
	clearEnvOverrides(t)
	custom := filepath.Join(t.TempDir(), "custom.json")
	os.WriteFile(custom, []byte(`{"Corp": {"issuer": "https://i", "kemory_url": "https://corp"}}`), 0o600)
	t.Setenv("KEMORY_ENVIRONMENTS_FILE", custom)
	if env, err := ResolveEnv("corp"); err != nil || env != "corp" {
		t.Fatalf("env from the override file: %v %v", env, err)
	}
	if p := EnvProfile("corp"); p.KemoryURL != "https://corp" {
		t.Fatalf("profile: %+v", p)
	}
}

func TestInvalidEnvironmentsFileYieldsOnlyBuiltIns(t *testing.T) {
	setHome(t)
	clearEnvOverrides(t)
	bad := filepath.Join(t.TempDir(), "environments.json")
	// "bad" has the wrong type, so decoding fails after "staging" was decoded.
	os.WriteFile(bad, []byte(`{"staging": {"issuer": "https://i"}, "bad": 5}`), 0o600)
	t.Setenv("KEMORY_ENVIRONMENTS_FILE", bad)
	if got := len(Environments()); got != len(builtinEnvironments) {
		t.Fatalf("want only built-ins, got %d envs", got)
	}
	_, err := ResolveEnv("staging")
	if err == nil || !strings.Contains(err.Error(), "unknown env 'staging'") {
		t.Fatalf("want unknown env, got %v", err)
	}
	if !strings.Contains(err.Error(), bad) {
		t.Fatalf("error should name the file %s: %v", bad, err)
	}
}

func TestUnreadableEnvironmentsFileYieldsOnlyBuiltIns(t *testing.T) {
	setHome(t)
	clearEnvOverrides(t)
	// A directory exists but cannot be read as a file.
	t.Setenv("KEMORY_ENVIRONMENTS_FILE", t.TempDir())
	if got := len(Environments()); got != len(builtinEnvironments) {
		t.Fatalf("want only built-ins, got %d envs", got)
	}
}

func TestDashboardURLOverridesProfile(t *testing.T) {
	setHome(t)
	clearEnvOverrides(t)
	t.Setenv("KEMORY_DASHBOARD_URL", "https://dash.example")
	if p := EnvProfile("prod"); p.DashboardURL != "https://dash.example" {
		t.Fatalf("dashboard override not applied: %s", p.DashboardURL)
	}
}

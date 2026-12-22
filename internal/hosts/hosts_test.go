package hosts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func setHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", filepath.Join(dir, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "AppData", "Local"))
	t.Setenv("KEMORY_LAUNCHER", "")
	t.Setenv("UV", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("COPILOT_HOME", "")
	apps := ApplicationsDirs
	ApplicationsDirs = func() []string { return []string{filepath.Join(dir, "Applications")} }
	t.Cleanup(func() { ApplicationsDirs = apps })
	return dir
}

// The guard must hold whatever the machine has set, so each variable starts
// outside the home that setHome makes.
func TestSetHomeKeepsEveryHostConfigInTheTempHome(t *testing.T) {
	outside := t.TempDir()
	for _, k := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "CODEX_HOME", "COPILOT_HOME"} {
		t.Setenv(k, outside)
	}
	home := setHome(t)
	inside := func(path string) bool {
		rel, err := filepath.Rel(home, path)
		return err == nil && filepath.IsLocal(rel)
	}
	// Only Windows reads these two, so check them directly on every OS.
	for _, k := range []string{"APPDATA", "LOCALAPPDATA"} {
		if v := os.Getenv(k); !inside(v) {
			t.Errorf("%s is outside the temp home: %q", k, v)
		}
	}
	for _, name := range Names {
		for _, path := range ConfigPaths(name) {
			if !inside(path) {
				t.Errorf("%s config is outside the temp home: %s", name, path)
			}
		}
	}
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func servers(t *testing.T, path string) map[string]map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.MCPServers
}

func TestAConfigWeCreatedDoesNotMakeAHostInstalled(t *testing.T) {
	home := setHome(t)
	mustWrite(t, filepath.Join(home, ".warp", ".mcp.json"), "{}")
	if Installed("warp") {
		t.Fatal("our own config counted as an installed app")
	}
	mustWrite(t, filepath.Join(home, ".warp", "settings.yaml"), "x")
	if !Installed("warp") {
		t.Fatal("an app file was not detected")
	}
	mustWrite(t, filepath.Join(home, ".claude.json"), "{}")
	if Installed("claude-code") {
		t.Fatal("claude-code is detected by ~/.claude, not by ~/.claude.json")
	}
}

func TestWriteEntryCreatesTheFileWithTheBridgeCommand(t *testing.T) {
	home := setHome(t)
	path := filepath.Join(home, ".cursor", "mcp.json")
	if err := WriteEntry("cursor", path, "kemory", LaunchFor("prod")); err != nil {
		t.Fatal(err)
	}
	got := servers(t, path)["kemory"]
	if got["command"] != "kemory" || strings.Join(toStrings(got["args"]), " ") != "--env prod mcp serve" {
		t.Fatalf("entry: %v", got)
	}
}

func TestWriteEntryLeavesTheUsersConfigAlone(t *testing.T) {
	home := setHome(t)
	path := filepath.Join(home, ".claude.json")
	original := "{\n  \"numStartups\": 12,\n  \"shell\": \"a && b\",\n  \"mcpServers\": {\n    \"other\": {\"command\": \"x\"}\n  }\n}\n"
	mustWrite(t, path, original)
	if err := WriteEntry("claude-code", path, "kemory", LaunchFor("prod")); err != nil {
		t.Fatal(err)
	}
	if err := WriteEntry("claude-code", path, "kemory", LaunchFor("prod")); err != nil { // idempotent
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	s := string(data)
	if !strings.Contains(s, `"shell": "a && b"`) || strings.Index(s, "numStartups") > strings.Index(s, "shell") {
		t.Fatalf("user content changed:\n%s", s)
	}
	srv := servers(t, path)
	if len(srv) != 2 || srv["other"]["command"] != "x" {
		t.Fatalf("servers: %v", srv)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Fatalf("file mode changed to %v", info.Mode().Perm())
		}
	}
}

func TestInvalidConfigIsRefusedAndUntouched(t *testing.T) {
	home := setHome(t)
	path := filepath.Join(home, ".cursor", "mcp.json")
	mustWrite(t, path, "{ not json ]")
	err := WriteEntry("cursor", path, "kemory", LaunchFor("prod"))
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("got %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "{ not json ]" {
		t.Fatal("invalid config was overwritten")
	}
}

func TestLaunchUnderNPX(t *testing.T) {
	setHome(t)
	t.Setenv("KEMORY_LAUNCHER", "npx")
	l := LaunchFor("india")
	if l.Command != "npx" || strings.Join(l.Args, " ") != "-y kemory --env india mcp serve" {
		t.Fatalf("launch: %+v", l)
	}
}

func TestRemoveEntriesDeletesOnlyWhatKemoryCreated(t *testing.T) {
	home := setHome(t)
	ours := filepath.Join(home, ".warp", ".mcp.json")
	if err := WriteEntry("warp", ours, "kemory", LaunchFor("prod")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveEntries("warp", ours, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".warp")); !os.IsNotExist(err) {
		t.Fatal("the file and dir kemory created should be gone")
	}

	shared := filepath.Join(home, ".cursor", "mcp.json")
	mustWrite(t, shared, `{"theme": "dark", "mcpServers": {"kemory": {}, "other": {}}}`)
	if err := RemoveEntries("cursor", shared, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	if srv := servers(t, shared); len(srv) != 1 || srv["other"] == nil {
		t.Fatalf("servers: %v", srv)
	}
}

func TestKemoryEntriesAndPluginDetection(t *testing.T) {
	home := setHome(t)
	path := filepath.Join(home, ".claude.json")
	mustWrite(t, path, `{"mcpServers": {"kemory": {}, "kemory-india": {}, "github": {}}}`)
	if got := KemoryEntries("claude-code", path); strings.Join(got, ",") != "kemory,kemory-india" {
		t.Fatalf("entries: %v", got)
	}
	if ClaudeCodePluginSettings() != "" {
		t.Fatal("no settings file, no plugin")
	}
	mustWrite(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins": {"kemory@kemory": true}}`)
	if ClaudeCodePluginSettings() == "" {
		t.Fatal("enabled plugin not detected")
	}
}

func TestResolveConfigPrefersAnExistingCandidate(t *testing.T) {
	home := setHome(t)
	win := filepath.Join(home, "AppData", "Roaming", "Claude", "claude_desktop_config.json")
	mustWrite(t, win, "{}")
	if got := ResolveConfig("claude-desktop"); got != win {
		t.Fatalf("got %s", got)
	}
	if ResolveConfig("nope") != "" {
		t.Fatal("unknown host resolved")
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestOnlyContinueIsDiscontinued(t *testing.T) {
	for _, name := range Names {
		t.Run(name, func(t *testing.T) {
			if Discontinued(name) != (name == "continue") {
				t.Fatalf("%s: discontinued = %v", name, Discontinued(name))
			}
		})
	}
}

func TestFilesAnOlderKemoryLeftDoNotMakeAnAppInstalled(t *testing.T) {
	home := setHome(t)
	kemoryOnly := `{"mcpServers": {"kemory": {"command": "kemory", "args": ["mcp", "serve"]}}}`
	mustWrite(t, filepath.Join(home, ".continue", "config.json"), kemoryOnly)
	mustWrite(t, filepath.Join(home, ".continue", "config.json.bak-20260616"), kemoryOnly)
	if Installed("continue") {
		t.Fatal("files holding only kemory entries are not the app")
	}
	mustWrite(t, filepath.Join(home, ".continue", "config.json"),
		`{"mcpServers": {"kemory": {"command": "kemory"}, "github": {"command": "gh"}}}`)
	if !Installed("continue") {
		t.Fatal("a config with the user's own servers is the app's")
	}
}

func TestAMacAppBundleMeansInstalledBeforeItsFirstLaunch(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("app bundles are a macOS thing")
	}
	home := setHome(t)
	if Installed("cursor") {
		t.Fatal("nothing installed yet")
	}
	if err := os.MkdirAll(filepath.Join(home, "Applications", "Cursor.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !Installed("cursor") {
		t.Fatal("Cursor.app means Cursor is installed")
	}
}

func TestEntryCommandReadsEachConfigShape(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct{ name, host, file, body, want string }{
		{"mcpServers json", "warp", "a.json", `{"mcpServers": {"kemory": {"command": "npx", "args": ["-y", "kemory"]}}}`, "npx"},
		{"toml", "codex", "b.toml", "[mcp_servers.kemory]\ncommand = \"/opt/kemory\"\n", "/opt/kemory"},
		{"command array", "opencode", "c.json", `{"mcp": {"kemory": {"type": "local", "command": ["uvx", "kemory"]}}}`, "uvx"},
		{"other server only", "warp", "d.json", `{"mcpServers": {"other": {"command": "x"}}}`, ""},
		{"missing file", "warp", "missing.json", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(dir, c.file)
			if c.body != "" {
				if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := EntryCommand(c.host, path, "kemory"); got != c.want {
				t.Errorf("%s %s: got %q, want %q", c.host, c.file, got, c.want)
			}
		})
	}
}

func TestRemoveEntriesEmptiesASymlinkedTarget(t *testing.T) {
	cases := []struct {
		name, host string
		link       func() string
		content    string
		want       string
	}{
		{
			"cursor json", "cursor", func() string { return filepath.Join(home(), ".cursor", "mcp.json") },
			`{"mcpServers": {"kemory": {"command": "npx"}}}`, "{}\n",
		},
		{
			"codex toml", "codex", func() string { return filepath.Join(home(), ".codex", "config.toml") },
			"[mcp_servers.kemory]\ncommand = \"npx\"\n", "",
		},
		{
			"zed jsonc", "zed", func() string { return filepath.Join(userConfigDir(), "zed", "settings.json") },
			`{"context_servers": {"kemory": {"command": "npx"}}}`, "{}\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := setHome(t)
			target := filepath.Join(dir, "dotfiles", filepath.Base(c.link()))
			mustWrite(t, target, c.content)
			if err := os.Chmod(target, 0o640); err != nil {
				t.Fatal(err)
			}
			link := c.link()
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}

			if err := RemoveEntries(c.host, link, []string{"kemory"}); err != nil {
				t.Fatal(err)
			}

			if got, err := os.Readlink(link); err != nil || got != target {
				t.Fatalf("link: %q, %v; want %q", got, err, target)
			}
			body, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if string(body) != c.want || strings.Contains(string(body), "kemory") {
				t.Fatalf("target: %q, want %q", body, c.want)
			}
			if runtime.GOOS != "windows" {
				if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o640 {
					t.Fatalf("target mode: %v, %v", info, err)
				}
			}
			for _, d := range []string{filepath.Dir(link), filepath.Dir(target)} {
				tmps, _ := filepath.Glob(filepath.Join(d, ".*.tmp"))
				if len(tmps) != 0 {
					t.Fatalf("temp files left in %s: %v", d, tmps)
				}
			}
		})
	}
}

func TestWriteEntryKeepsASymlinkedConfigALink(t *testing.T) {
	cases := []struct {
		name, host string
		link       func() string
		target     string // relative to the home directory
		relative   bool
		before     string
		keep       string // text that must survive in the target
	}{
		{
			"cursor, absolute link", "cursor",
			func() string { return filepath.Join(home(), ".cursor", "mcp.json") },
			"dotfiles/cursor/mcp.json", false,
			`{"mcpServers": {"other": {"command": "x"}}}`,
			`"other"`,
		},
		{
			"cursor, relative link", "cursor",
			func() string { return filepath.Join(home(), ".cursor", "mcp.json") },
			"dotfiles/cursor/mcp.json", true,
			`{"mcpServers": {"other": {"command": "x"}}}`,
			`"other"`,
		},
		{
			"codex, toml", "codex",
			func() string { return filepath.Join(home(), ".codex", "config.toml") },
			"dotfiles/codex/config.toml", false,
			"model = \"gpt\"\n",
			`model = "gpt"`,
		},
		{
			"zed, jsonc", "zed",
			func() string { return filepath.Join(userConfigDir(), "zed", "settings.json") },
			"dotfiles/zed/settings.json", false,
			"// my theme\n{\"theme\": \"One\"}\n",
			`// my theme`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := setHome(t)
			target := filepath.Join(dir, filepath.FromSlash(c.target))
			mustWrite(t, target, c.before)
			link := c.link()
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			linkTarget := target
			if c.relative {
				rel, err := filepath.Rel(filepath.Dir(link), target)
				if err != nil {
					t.Fatal(err)
				}
				linkTarget = rel
			}
			if err := os.Symlink(linkTarget, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}

			if err := WriteEntry(c.host, link, "kemory", LaunchFor("prod")); err != nil {
				t.Fatal(err)
			}

			info, err := os.Lstat(link)
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("the link was replaced: %v, %v", info, err)
			}
			if got, err := os.Readlink(link); err != nil || got != linkTarget {
				t.Fatalf("link now points at %q (%v), want %q", got, err, linkTarget)
			}
			data, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if s := string(data); !strings.Contains(s, "kemory") || !strings.Contains(s, c.keep) {
				t.Fatalf("target after the write:\n%s", s)
			}
			for _, d := range []string{filepath.Dir(link), filepath.Dir(target)} {
				if tmps, _ := filepath.Glob(filepath.Join(d, ".*.tmp")); len(tmps) != 0 {
					t.Fatalf("temp files left behind: %v", tmps)
				}
			}
		})
	}
}

func TestWriteEntryKeepsTheModeOfASymlinkedTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are not meaningful on windows")
	}
	dir := setHome(t)
	target := filepath.Join(dir, "dotfiles", "mcp.json")
	mustWrite(t, target, "{}") // mustWrite creates it 0600
	link := filepath.Join(dir, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := WriteEntry("cursor", link, "kemory", LaunchFor("prod")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("target mode: %v, %v", info, err)
	}
}

func TestWriteEntryRefusesADanglingSymlink(t *testing.T) {
	dir := setHome(t)
	target := filepath.Join(dir, "dotfiles", "cursor", "mcp.json")
	link := filepath.Join(dir, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	err := WriteEntry("cursor", link, "kemory", LaunchFor("prod"))
	if err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("want an error naming %s, got %v", link, err)
	}
	if got, rerr := os.Readlink(link); rerr != nil || got != target {
		t.Fatalf("link changed: %q, %v", got, rerr)
	}
	if _, serr := os.Stat(target); !os.IsNotExist(serr) {
		t.Fatalf("the target was created: %v", serr)
	}
}

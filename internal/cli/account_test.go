package cli

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/SeKondBrainAILabs/kemory-cli/internal/releases"

	"github.com/SeKondBrainAILabs/kemory-cli/internal/exits"
)

func TestStatsSummaryPrintsTheWindowAndCost(t *testing.T) {
	setHome(t)
	newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/analytics/recall/summary": jsonReply(200, `{"window_days": 30, "recalls": 4, "empty_recalls": 1, "first_recorded_at": "2026-10-01T00:00:00Z",
			"tokens_injected": 12345, "by_namespace": [{"namespace": "project:kemory", "recalls": 4, "tokens_injected": 12345}]}`),
	})
	code, out, _ := run(t, "stats")
	for _, want := range []string{"30 days (recording since 2026-10-01)", "1 (25%)", "12,345", "By namespace · 30d"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q (exit %d):\n%s", want, code, out)
		}
	}
	if strings.Contains(strings.ToLower(out), "saved") {
		t.Fatal("stats must never claim savings")
	}
}

func TestStatsWithNoRecallsExplainsWhatThatMeans(t *testing.T) {
	setHome(t)
	newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/analytics/recall/summary": jsonReply(200, `{"window_days": 7, "recalls": 0}`),
	})
	_, out, _ := run(t, "stats", "--days", "7")
	if !strings.Contains(out, "No recalls recorded in the last 7 days") || !strings.Contains(out, "not that your memories are unhelpful") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestStatsMemoriesViewsAndGuards(t *testing.T) {
	setHome(t)
	v := newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/analytics/recall/memories": jsonReply(200, `{"window_days": 30, "total_memories": 10, "never_recalled": 4,
			"covers_full_window": false, "first_recorded_at": "2026-10-10T00:00:00Z", "rows": []}`),
	})
	_, out, _ := run(t, "stats", "memories", "--never-recalled")
	if !strings.Contains(out, "Not enough history yet") || !strings.Contains(out, "fully covered on 2026-11-09") {
		t.Fatalf("the count must be withheld until the window is covered:\n%s", out)
	}
	if v.methods["/api/v1/analytics/recall/memories"] != http.MethodGet {
		t.Fatal("no request made")
	}
	for _, c := range []struct {
		name string
		args []string
	}{
		{"never recalled and rated down", []string{"stats", "memories", "--never-recalled", "--rated-down"}},
		{"never recalled sorted by recalls", []string{"stats", "memories", "--never-recalled", "--sort", "recalls"}},
		{"rated down sorted by age", []string{"stats", "memories", "--rated-down", "--sort", "age"}},
		{"sort by size", []string{"stats", "memories", "--sort", "size"}},
		{"days too large", []string{"stats", "--days", "400"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if code, _, _ := run(t, c.args...); code != exits.Usage {
				t.Fatalf("%v: got %d", c.args, code)
			}
		})
	}
}

func TestKeysCreatePrintsTheKeyAndWarnsWhenPending(t *testing.T) {
	setHome(t)
	v := newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/agents": jsonReply(201, `{"agent_id": "ag-1", "api_key": "km_secret", "status": "pending_approval"}`),
	})
	code, out, errOut := run(t, "-q", "keys", "create", "--name", "ci", "--for", "cursor-cloud")
	if code != 0 || !strings.Contains(out, "km_secret") || !strings.Contains(errOut, "kemory keys approve ag-1") {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
	body := v.bodies["/api/v1/agents"]
	if !strings.HasPrefix(body["agent_description"].(string), "[agent=cursor-cloud] ") {
		t.Fatalf("label not tagged: %v", body)
	}
	if scopes := body["declared_scopes"].([]any); len(scopes) != 1 {
		t.Fatalf("keys must be read-only without --write: %v", scopes)
	}
}

func TestKeysCreateWithWriteDeclaresReadAndWriteScopesWithTheReason(t *testing.T) {
	setHome(t)
	v := newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/agents": jsonReply(201, `{"agent_id": "ag-1", "api_key": "kemory_newKey", "status": "active"}`),
	})
	code, out, errOut := run(t, "keys", "create", "--name", "x", "--write", "--reason", "r")
	if code != 0 {
		t.Fatalf("got exit %d\n%s\n%s", code, out, errOut)
	}
	body := v.bodies["/api/v1/agents"]
	want := []any{
		map[string]any{"scope": "memory:read", "reason": "r"},
		map[string]any{"scope": "memory:write", "reason": "r"},
	}
	if !reflect.DeepEqual(body["declared_scopes"], want) {
		t.Fatalf("declared_scopes = %v, want %v", body["declared_scopes"], want)
	}
	if body["agent_name"] != "x" {
		t.Fatalf("agent_name = %v", body["agent_name"])
	}
	if v.methods["/api/v1/agents"] != http.MethodPost {
		t.Fatalf("method %q", v.methods["/api/v1/agents"])
	}
}

func TestKeysCreateFailureExitsWithTheStatusCodeAndPrintsNoKey(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		detail string
		exit   int
	}{
		{403, `{"detail": "not allowed to create keys"}`, "not allowed to create keys", exits.Forbidden},
		{409, `{"detail": "agent name already exists"}`, "agent name already exists", exits.Conflict},
		{500, `{"detail": "internal error"}`, "internal error", exits.Failure},
	} {
		t.Run(fmt.Sprint(c.status), func(t *testing.T) {
			setHome(t)
			newFakeVault(t, map[string]func(http.ResponseWriter){
				"/api/v1/agents": jsonReply(c.status, c.body),
			})
			code, out, errOut := run(t, "keys", "create", "--name", "x", "--write", "--reason", "r")
			if code != c.exit {
				t.Fatalf("got exit %d, want %d\n%s\n%s", code, c.exit, out, errOut)
			}
			for _, want := range []string{fmt.Sprintf("Key creation failed: %d", c.status), c.detail} {
				if !strings.Contains(errOut, want) {
					t.Fatalf("missing %q in stderr:\n%s", want, errOut)
				}
			}
			for _, bad := range []string{"Key created", "api_key"} {
				if strings.Contains(out+errOut, bad) {
					t.Fatalf("failure printed %q:\n%s\n%s", bad, out, errOut)
				}
			}
		})
	}
}

func TestKeysListShowsTheAgentLabel(t *testing.T) {
	setHome(t)
	newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/agents": jsonReply(200, `[{"agent_id": "ag-1", "agent_name": "ci", "agent_description": "[agent=cursor-cloud] x", "status": "active"}]`),
	})
	_, out, _ := run(t, "keys", "list")
	if !strings.Contains(out, "cursor-cloud") || !strings.Contains(out, "active") {
		t.Fatalf("got:\n%s", out)
	}
}

const agentID = "fb232383-fe27-48cf-b0ed-45f67c63de3f"

func TestKeysRevokeAsksAndDeleteNeedsRevokeFirst(t *testing.T) {
	setHome(t)
	v := newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/agents/" + agentID + "/revoke": jsonReply(200, `{}`),
		"/api/v1/agents/" + agentID:             jsonReply(400, `{"detail": "not revoked"}`),
	})
	withStdin(t, "\n")
	if code, _, _ := run(t, "keys", "revoke", agentID); code == 0 {
		t.Fatal("declining must not revoke")
	}
	if _, called := v.methods["/api/v1/agents/"+agentID+"/revoke"]; called {
		t.Fatal("revoke was sent without confirmation")
	}
	if code, out, _ := run(t, "keys", "revoke", agentID, "--yes"); code != 0 || !strings.Contains(out, "revoked") {
		t.Fatalf("got %d %q", code, out)
	}
	if code, _, errOut := run(t, "keys", "delete", agentID); code != exits.Conflict || !strings.Contains(errOut, "revoked first") {
		t.Fatalf("got %d %q", code, errOut)
	}
}

func noBodyReply(status int) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) { w.WriteHeader(status) }
}

func TestKeysRotatePrintsTheNewKeyAndSaysTheOldOneIsInvalid(t *testing.T) {
	path := "/api/v1/agents/" + agentID + "/rotate-key"
	for _, status := range []int{200, 201} {
		setHome(t)
		v := newFakeVault(t, map[string]func(http.ResponseWriter){
			path: jsonReply(status, `{"agent_id": "`+agentID+`", "api_key": "kemory_rotatedKey", "status": "active"}`),
		})
		code, out, errOut := run(t, "keys", "rotate", agentID)
		if code != 0 {
			t.Fatalf("%d: got exit %d\n%s\n%s", status, code, out, errOut)
		}
		for _, want := range []string{"Key rotated. The old key is now invalid.", "agent_id : " + agentID, "api_key  : kemory_rotatedKey"} {
			if !strings.Contains(out, want) {
				t.Fatalf("%d: missing %q in stdout:\n%s", status, want, out)
			}
		}
		if v.methods[path] != http.MethodPost {
			t.Fatalf("%d: method %q", status, v.methods[path])
		}
	}
}

func TestKeysRotateWarnsWhenTheNewKeyIsPendingApproval(t *testing.T) {
	setHome(t)
	path := "/api/v1/agents/" + agentID + "/rotate-key"
	newFakeVault(t, map[string]func(http.ResponseWriter){
		path: jsonReply(200, `{"agent_id": "`+agentID+`", "api_key": "kemory_rotatedKey", "status": "pending_approval"}`),
	})
	code, out, errOut := run(t, "keys", "rotate", agentID)
	all := out + errOut
	if code != 0 {
		t.Fatalf("got exit %d\n%s", code, all)
	}
	for _, want := range []string{"status      : pending_approval", "kemory keys approve " + agentID} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q:\n%s", want, all)
		}
	}
}

func TestKeysApprovePrintsTheNewStatus(t *testing.T) {
	path := "/api/v1/agents/" + agentID + "/approve"
	for body, want := range map[string]string{
		`{"status": "active"}`: "Agent approved — status is now active.",
		`{}`:                   "status is now ?.",
	} {
		setHome(t)
		v := newFakeVault(t, map[string]func(http.ResponseWriter){path: jsonReply(200, body)})
		code, out, errOut := run(t, "keys", "approve", agentID)
		if code != 0 || !strings.Contains(out+errOut, want) {
			t.Fatalf("%s: got %d\n%s\n%s", body, code, out, errOut)
		}
		if v.methods[path] != http.MethodPost {
			t.Fatalf("%s: method %q", body, v.methods[path])
		}
	}
}

func TestKeysDeleteSucceedsOn204And200(t *testing.T) {
	path := "/api/v1/agents/" + agentID
	for _, reply := range []func(http.ResponseWriter){noBodyReply(204), jsonReply(200, `{}`)} {
		setHome(t)
		v := newFakeVault(t, map[string]func(http.ResponseWriter){path: reply})
		code, out, errOut := run(t, "keys", "delete", agentID)
		if code != 0 || !strings.Contains(out+errOut, "Agent deleted.") {
			t.Fatalf("got %d\n%s\n%s", code, out, errOut)
		}
		if v.methods[path] != http.MethodDelete {
			t.Fatalf("method %q", v.methods[path])
		}
	}
}

func TestKeysAgentCommandsMapAPIFailuresToExitCodes(t *testing.T) {
	base := "/api/v1/agents/" + agentID
	cmds := []struct {
		args   []string
		path   string
		method string
		label  string
	}{
		{[]string{"keys", "rotate", agentID}, base + "/rotate-key", http.MethodPost, "Key rotation"},
		{[]string{"keys", "approve", agentID}, base + "/approve", http.MethodPost, "Approval"},
		{[]string{"keys", "revoke", agentID, "--yes"}, base + "/revoke", http.MethodPost, "Revocation"},
		{[]string{"keys", "delete", agentID}, base, http.MethodDelete, "Deletion"},
	}
	statuses := []struct{ status, exit int }{{403, exits.Forbidden}, {500, exits.Failure}}
	for _, c := range cmds {
		for _, s := range statuses {
			setHome(t)
			v := newFakeVault(t, map[string]func(http.ResponseWriter){
				c.path: jsonReply(s.status, `{"detail": "nope"}`),
			})
			code, out, errOut := run(t, c.args...)
			want := fmt.Sprintf("%s failed: %d", c.label, s.status)
			if code != s.exit || !strings.Contains(errOut, want) {
				t.Fatalf("%s %d: got exit %d, stderr %q", c.label, s.status, code, errOut)
			}
			if v.methods[c.path] != c.method {
				t.Fatalf("%s %d: request not sent, method %q", c.label, s.status, v.methods[c.path])
			}
			if strings.Contains(out, "api_key") {
				t.Fatalf("%s %d: failure printed a key line:\n%s", c.label, s.status, out)
			}
		}
	}
}

func TestKeysAgentCommandsRejectAnAPIKeyWithoutSendingOrEchoingIt(t *testing.T) {
	setHome(t)
	v := newFakeVault(t, map[string]func(http.ResponseWriter){})
	const key = "kemory_3xampleKeyNotARealOne000000000000"
	for _, cmd := range []string{"approve", "rotate", "revoke", "delete"} {
		t.Run(cmd, func(t *testing.T) {
			code, out, errOut := run(t, "keys", cmd, key)
			if code != exits.Usage || !strings.Contains(errOut, "that is an API key, not an agent ID") {
				t.Fatalf("%s: got %d %q", cmd, code, errOut)
			}
			if strings.Contains(out+errOut, key) {
				t.Fatalf("%s echoed the key back:\n%s%s", cmd, out, errOut)
			}
		})
	}
	if code, _, errOut := run(t, "keys", "approve", "ag-1"); code != exits.Usage || !strings.Contains(errOut, "is not an agent ID") {
		t.Fatalf("non-UUID: got %d %q", code, errOut)
	}
	if len(v.methods) != 0 {
		t.Fatalf("a request was sent: %v", v.methods)
	}
}

func TestTelemetry(t *testing.T) {
	setHome(t)
	v := newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/user/telemetry-preference": jsonReply(200, `{"opted_in": false}`),
	})
	if code, out, _ := run(t, "telemetry", "off"); code != 0 || !strings.Contains(out, "telemetry: off") {
		t.Fatalf("got %d %q", code, out)
	}
	if v.methods["/api/v1/user/telemetry-preference"] != http.MethodPut || v.bodies["/api/v1/user/telemetry-preference"]["opted_in"] != false {
		t.Fatalf("request: %v %v", v.methods, v.bodies)
	}
	if code, _, _ := run(t, "telemetry", "maybe"); code != exits.Usage {
		t.Fatalf("bad state: %d", code)
	}
}

func TestBrowsePointsAtTheDashboard(t *testing.T) {
	setHome(t)
	_, out, _ := run(t, "browse")
	if !strings.Contains(out, "https://kemory.sekondbrain.ai/memories") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestUpgradeNamesTheInstallersCommand(t *testing.T) {
	setHome(t)
	fakeReleases(t, `[{"tag_name": "cli-v9.9.9", "assets": [{"name": "kemory-linux-x64.tar.gz"}]}]`)
	old := executablePath
	t.Cleanup(func() { executablePath = old })
	cases := []struct{ name, exe, want string }{
		{"homebrew", "/opt/homebrew/Cellar/kemory/0.7.0/libexec/kemory", "brew upgrade kemory"},
		{"uv", "/home/a/.local/share/uv/tools/kemory/bin/kemory", "uv tool upgrade kemory"},
		{"pipx", "/home/a/.local/pipx/venvs/kemory/bin/kemory", "pipx upgrade kemory"},
		{"npm", "/usr/lib/node_modules/kemory/bin/kemory", "npm install -g kemory@9.9.9"},
		{"direct download", "/usr/local/bin/kemory", "Download 9.9.9"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			executablePath = func() (string, error) { return c.exe, nil }
			code, out, _ := run(t, "upgrade")
			if code != 0 || !strings.Contains(out, c.want) {
				t.Fatalf("%s: got %d\n%s", c.exe, code, out)
			}
		})
	}
	t.Setenv("KEMORY_LAUNCHER", "npx")
	if _, out, _ := run(t, "upgrade"); !strings.Contains(out, "npx always runs the newest release") {
		t.Fatalf("npx: %s", out)
	}
}

func TestCompletionScripts(t *testing.T) {
	setHome(t)
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			code, out, _ := run(t, "completion", shell)
			if code != 0 || !strings.Contains(out, "kemory") {
				t.Fatalf("%s: got %d", shell, code)
			}
		})
	}
}

func TestUpgradeAcceptsThePythonCLIsYesFlag(t *testing.T) {
	setHome(t)
	fakeReleases(t, `[{"tag_name": "cli-v9.9.9", "assets": [{"name": "kemory-linux-x64.tar.gz"}]}]`)
	for _, flag := range []string{"--yes", "-y"} {
		t.Run(flag, func(t *testing.T) {
			if code, _, errOut := run(t, "upgrade", flag); code != 0 {
				t.Fatalf("%s: got %d %q", flag, code, errOut)
			}
		})
	}
}

func TestUpgradeCheckDoesNotClaimANewerVersionItCannotCompare(t *testing.T) {
	setHome(t) // version.Version is "dev" in tests
	fakeReleases(t, `[{"tag_name": "cli-v0.6.14", "assets": [{"name": "kemory-linux-x64.tar.gz"}]}]`)
	_, out, _ := run(t, "upgrade", "--check")
	if strings.Contains(out, "A newer version is available") || !strings.Contains(out, "Could not tell") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestUpgradeRunsTheInstallersOwnCommand(t *testing.T) {
	setHome(t)
	fakeReleases(t, `[{"tag_name": "cli-v9.9.9", "assets": [{"name": "kemory-linux-x64.tar.gz"}]}]`)
	t.Setenv("KEMORY_LAUNCHER", "npm")
	var ran []string
	runUpgrade = func(argv []string) error { ran = argv; return nil }

	code, out, _ := run(t, "upgrade", "--yes")
	if code != 0 || strings.Join(ran, " ") != "npm install -g kemory@9.9.9" || !strings.Contains(out, "Upgraded to 9.9.9") {
		t.Fatalf("got %d %v\n%s", code, ran, out)
	}

	ran = nil
	interactive := stdinIsTerminal
	t.Cleanup(func() { stdinIsTerminal = interactive })
	withStdin(t, "n\n")
	stdinIsTerminal = func() bool { return true }
	if _, out, _ := run(t, "upgrade"); ran != nil || !strings.Contains(out, "Not upgraded") {
		t.Fatalf("declining must not upgrade: %v\n%s", ran, out)
	}

	runUpgrade = func([]string) error { return errors.New("exit status 1") }
	if code, _, errOut := run(t, "upgrade", "--yes"); code == 0 || !strings.Contains(errOut, "npm install -g kemory@9.9.9") {
		t.Fatalf("a failed upgrade must say what to run: %d %q", code, errOut)
	}
}

func TestUpgradeOffersAnNPMInstallWhatNPMHas(t *testing.T) {
	setHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/npm" {
			_, _ = w.Write([]byte(`{"version": "9.9.8"}`))
			return
		}
		_, _ = w.Write([]byte(`[{"tag_name": "cli-v9.9.9", "assets": [{"name": "kemory-linux-x64.tar.gz"}]}]`))
	}))
	t.Cleanup(srv.Close)
	old, oldNPM := releases.URL, releases.NPMURL
	releases.URL, releases.NPMURL = srv.URL, srv.URL+"/npm"
	t.Cleanup(func() { releases.URL, releases.NPMURL = old, oldNPM })
	t.Setenv("KEMORY_LAUNCHER", "npm")
	var ran []string
	runUpgrade = func(argv []string) error { ran = argv; return nil }

	// 9.9.9 is on GitHub, but its npm publish has not landed: npm can only
	// install 9.9.8.
	if code, out, _ := run(t, "upgrade", "--yes"); code != 0 || strings.Join(ran, " ") != "npm install -g kemory@9.9.8" {
		t.Fatalf("got %d %v\n%s", code, ran, out)
	}
}

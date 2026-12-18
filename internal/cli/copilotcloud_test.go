package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SeKondBrainAILabs/kemory-cli/internal/exits"
)

// fakeRepo stands in for git in a working tree whose origin is remote, and
// for gh storing secrets, which it records or refuses with ghErr.
func fakeRepo(t *testing.T, remote string, ghErr error) (root string, secrets map[string]string) {
	t.Helper()
	root = t.TempDir()
	secrets = map[string]string{}
	oldGit, oldSecret := gitOutput, setAgentsSecret
	gitOutput = func(_ string, args ...string) (string, error) {
		if args[0] == "rev-parse" {
			return root, nil
		}
		return remote, nil
	}
	setAgentsSecret = func(repo, name, value string) error {
		if ghErr != nil {
			return ghErr
		}
		secrets[repo+" "+name] = value
		return nil
	}
	t.Cleanup(func() { gitOutput, setAgentsSecret = oldGit, oldSecret })
	return root, secrets
}

// fakeAgents serves the agents API, by method and path, recording each call.
func fakeAgents(t *testing.T, list string) (*httptest.Server, *[]string) {
	t.Helper()
	return fakeAgentsFailing(t, list, nil)
}

// fakeAgentsFailing is fakeAgents, except that a route named in status answers
// that status with a small JSON error. The routes are "list", "create",
// "rotate" and "approve".
func fakeAgentsFailing(t *testing.T, list string, status map[string]int) (*httptest.Server, *[]string) {
	t.Helper()
	failing := func(w http.ResponseWriter, route string) bool {
		code, ok := status[route]
		if !ok {
			return false
		}
		// The detail is a string: an object with a code would read as a residency refusal.
		detail := "boom"
		if code == http.StatusForbidden {
			detail = "not allowed"
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, `{"detail":"`+detail+`"}`)
		return true
	}
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Header.Get("Authorization") != "Bearer at":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agents":
			if !failing(w, "list") {
				_, _ = io.WriteString(w, list)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agents":
			if failing(w, "create") {
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"agent_id": "ag-new", "api_key": "kemory_new", "status": "pending_approval"}`)
		case strings.HasSuffix(r.URL.Path, "/rotate-key"):
			if failing(w, "rotate") {
				return
			}
			_, _ = io.WriteString(w, `{"agent_id": "`+agentID+`", "api_key": "kemory_rotated", "status": "active"}`)
		case strings.HasSuffix(r.URL.Path, "/approve"):
			if failing(w, "approve") {
				return
			}
			_, _ = io.WriteString(w, `{"status": "active"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	saveCreds(t, srv.URL)
	return srv, &calls
}

func TestConnectCopilotCloudWritesHooksAndStoresAnApprovedKey(t *testing.T) {
	setHome(t)
	root, secrets := fakeRepo(t, "git@github.com:acme/widgets.git", nil)
	srv, calls := fakeAgents(t, `[]`)
	t.Setenv("KEMORY_URL", srv.URL)

	code, out, errOut := run(t, "connect", "copilot-cloud")
	if code != 0 {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
	created := strings.Join(*calls, "\n")
	if !strings.Contains(created, `"agent_name":"copilot-cloud acme/widgets"`) || !strings.Contains(created, "memory:write") ||
		!strings.Contains(created, "/api/v1/agents/ag-new/approve") {
		t.Fatalf("calls:\n%s", created)
	}
	if secrets["acme/widgets KEMORY_API_KEY"] != "kemory_new" || secrets["acme/widgets COPILOT_MCP_KEMORY_API_KEY"] != "kemory_new" {
		t.Fatalf("secrets: %v", secrets)
	}
	if strings.Contains(out, "kemory_new") {
		t.Fatal("a key stored as a secret is not printed")
	}

	var hooks struct {
		Hooks map[string][]struct {
			Bash       string `json:"bash"`
			TimeoutSec int    `json:"timeoutSec"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(root, ".github", "hooks", "kemory.json"))), &hooks); err != nil {
		t.Fatal(err)
	}
	if got := hooks.Hooks["sessionStart"]; len(got) != 1 || got[0].Bash != "npx -y kemory --env prod hook session-start --agent copilot" {
		t.Fatalf("hooks: %+v", hooks)
	}
	if got := hooks.Hooks["sessionEnd"]; len(got) != 1 || !strings.HasSuffix(got[0].Bash, "hook capture --agent copilot --event SessionEnd") {
		t.Fatalf("hooks: %+v", hooks)
	}

	for _, want := range []string{`"url": "` + srv.URL + `/mcp/v1"`, `"X-API-Key": "$COPILOT_MCP_KEMORY_API_KEY"`, "add 127.0.0.1:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestConnectCopilotCloudRotatesTheRepositorysKey(t *testing.T) {
	setHome(t)
	_, secrets := fakeRepo(t, "https://github.com/acme/widgets", nil)
	srv, calls := fakeAgents(t, `[{"agent_id": "`+agentID+`", "agent_name": "copilot-cloud acme/widgets"}]`)
	t.Setenv("KEMORY_URL", srv.URL)

	if code, out, errOut := run(t, "connect", "copilot-cloud"); code != 0 {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
	if got := strings.Join(*calls, "\n"); strings.Contains(got, "POST /api/v1/agents ") || !strings.Contains(got, "/rotate-key") {
		t.Fatalf("calls:\n%s", got)
	}
	if secrets["acme/widgets KEMORY_API_KEY"] != "kemory_rotated" {
		t.Fatalf("secrets: %v", secrets)
	}
}

func TestConnectCopilotCloudPrintsTheKeyWhenGhCannotStoreIt(t *testing.T) {
	setHome(t)
	fakeRepo(t, "git@github.com:acme/widgets.git", errors.New("gh not found"))
	srv, _ := fakeAgents(t, `[]`)
	t.Setenv("KEMORY_URL", srv.URL)

	code, out, errOut := run(t, "connect", "copilot-cloud")
	if code != 0 || !strings.Contains(out, "api_key : kemory_new") || !strings.Contains(errOut, "gh not found") {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
}

func TestConnectCopilotCloudReportsAFailedAgentList(t *testing.T) {
	setHome(t)
	_, secrets := fakeRepo(t, "git@github.com:acme/widgets.git", nil)
	srv, calls := fakeAgentsFailing(t, `[]`, map[string]int{"list": http.StatusInternalServerError})
	t.Setenv("KEMORY_URL", srv.URL)

	code, out, errOut := run(t, "connect", "copilot-cloud")
	if code != exits.Failure || !strings.Contains(errOut, "GET /api/v1/agents failed: 500") {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
	if got := strings.Join(*calls, "\n"); strings.Contains(got, "POST ") {
		t.Fatalf("a failed list makes no key; calls:\n%s", got)
	}
	if len(secrets) != 0 {
		t.Fatalf("secrets: %v", secrets)
	}
}

func TestConnectCopilotCloudReportsARefusedKeyCreation(t *testing.T) {
	setHome(t)
	_, secrets := fakeRepo(t, "git@github.com:acme/widgets.git", nil)
	srv, calls := fakeAgentsFailing(t, `[]`, map[string]int{"create": http.StatusForbidden})
	t.Setenv("KEMORY_URL", srv.URL)

	code, out, errOut := run(t, "connect", "copilot-cloud")
	if code != exits.Forbidden || !strings.Contains(errOut, "Key creation failed: 403") {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
	if got := strings.Join(*calls, "\n"); strings.Contains(got, "/approve") {
		t.Fatalf("a refused key is not approved; calls:\n%s", got)
	}
	if len(secrets) != 0 {
		t.Fatalf("secrets: %v", secrets)
	}
}

func TestConnectCopilotCloudReportsAFailedKeyRotation(t *testing.T) {
	setHome(t)
	_, secrets := fakeRepo(t, "https://github.com/acme/widgets", nil)
	srv, calls := fakeAgentsFailing(t, `[{"agent_id": "`+agentID+`", "agent_name": "copilot-cloud acme/widgets"}]`,
		map[string]int{"rotate": http.StatusInternalServerError})
	t.Setenv("KEMORY_URL", srv.URL)

	code, out, errOut := run(t, "connect", "copilot-cloud")
	if code != exits.Failure || !strings.Contains(errOut, "Key creation failed: 500") {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
	got := strings.Join(*calls, "\n")
	if !strings.Contains(got, "/rotate-key") || strings.Contains(got, "POST /api/v1/agents ") || strings.Contains(got, "/approve") {
		t.Fatalf("a failed rotation neither creates nor approves; calls:\n%s", got)
	}
	if len(secrets) != 0 {
		t.Fatalf("secrets: %v", secrets)
	}
}

func TestConnectCopilotCloudReportsAFailedApprovalOfANewKey(t *testing.T) {
	setHome(t)
	_, secrets := fakeRepo(t, "git@github.com:acme/widgets.git", nil)
	srv, calls := fakeAgentsFailing(t, `[]`, map[string]int{"approve": http.StatusInternalServerError})
	t.Setenv("KEMORY_URL", srv.URL)

	code, out, errOut := run(t, "connect", "copilot-cloud")
	if code != exits.Failure || !strings.Contains(errOut, "Approval failed: 500") {
		t.Fatalf("got %d\n%s\n%s", code, out, errOut)
	}
	got := strings.Join(*calls, "\n")
	if !strings.Contains(got, "POST /api/v1/agents ") || !strings.Contains(got, "POST /api/v1/agents/ag-new/approve") {
		t.Fatalf("calls:\n%s", got)
	}
	if len(secrets) != 0 {
		t.Fatalf("secrets: %v", secrets)
	}
	if strings.Contains(out, "kemory_new") || strings.Contains(errOut, "kemory_new") {
		t.Fatalf("an unapproved key is never printed\n%s\n%s", out, errOut)
	}
}

func TestConnectCopilotCloudNeedsAGitHubRepository(t *testing.T) {
	setHome(t)
	fakeRepo(t, "https://gitlab.com/acme/widgets.git", nil)
	if code, _, errOut := run(t, "connect", "copilot-cloud"); code != exits.Usage || !strings.Contains(errOut, "--repo") {
		t.Fatalf("got %d %s", code, errOut)
	}
}

func TestHooksAuthenticateWithKemoryAPIKey(t *testing.T) {
	setHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer kemory_key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, contextReply)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("KEMORY_URL", srv.URL)
	t.Setenv("KEMORY_API_KEY", "kemory_key")

	withStdin(t, `{"sessionId": "s1", "source": "new"}`)
	if code, out, _ := run(t, "hook", "session-start", "--agent", "copilot"); code != 0 || !strings.Contains(out, `"additionalContext"`) {
		t.Fatalf("got %d %q", code, out)
	}
}

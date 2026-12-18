package cli

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SeKondBrainAILabs/kemory-cli/internal/exits"
)

func TestExportFailureKeepsTheExistingFile(t *testing.T) {
	home := setHome(t)
	newFakeVault(t, map[string]func(http.ResponseWriter){
		"/api/v1/memories/export": jsonReply(500, `{"detail": "boom"}`),
	})
	path := filepath.Join(home, "vault.json")
	if err := os.WriteFile(path, []byte(`[{"memory_id": "old"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, _ := run(t, "export", "-o", path)
	data, _ := os.ReadFile(path)
	if code == 0 || string(data) != `[{"memory_id": "old"}]` {
		t.Fatalf("exit %d, file now %q", code, data)
	}
	entries, _ := os.ReadDir(home)
	for _, e := range entries {
		if e.Name() != "vault.json" && filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

const (
	partialExport = `[{"memory_id": "1"},`
	oldExport     = `[{"memory_id": "old"}]`
)

// truncatedExportReply promises 1000 bytes, sends 20 and returns, so net/http
// drops the connection and the client's body read ends in an unexpected EOF.
func truncatedExportReply(w http.ResponseWriter) {
	w.Header().Set("Content-Length", "1000")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, partialExport)
}

func requireNoTempFiles(t *testing.T, home string) {
	t.Helper()
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func writeOldExport(t *testing.T, home string) string {
	t.Helper()
	path := filepath.Join(home, "vault.json")
	if err := os.WriteFile(path, []byte(oldExport), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExportToFileKeepsTheExistingFileWhenTheStreamDiesMidBody(t *testing.T) {
	home := setHome(t)
	newFakeVault(t, map[string]func(http.ResponseWriter){"/api/v1/memories/export": truncatedExportReply})
	path := writeOldExport(t, home)
	code, out, errOut := run(t, "export", "-o", path)
	if code != exits.Network {
		t.Fatalf("exit %d, want %d; stderr %q", code, exits.Network, errOut)
	}
	data, _ := os.ReadFile(path)
	if string(data) != oldExport {
		t.Fatalf("file now %q", data)
	}
	requireNoTempFiles(t, home)
	if !strings.Contains(errOut, "The output is incomplete") {
		t.Fatalf("stderr %q", errOut)
	}
	if strings.Contains(out, "Wrote") {
		t.Fatalf("stdout %q", out)
	}
}

func TestExportToStdoutExitsNetworkWhenTheStreamDiesMidBody(t *testing.T) {
	setHome(t)
	newFakeVault(t, map[string]func(http.ResponseWriter){"/api/v1/memories/export": truncatedExportReply})
	code, out, errOut := run(t, "export")
	if code != exits.Network {
		t.Fatalf("exit %d, want %d; stderr %q", code, exits.Network, errOut)
	}
	// Today the partial bytes stay on stdout; pinned so a change is deliberate.
	if out != partialExport {
		t.Fatalf("stdout %q", out)
	}
	if !strings.Contains(errOut, "The output is incomplete") {
		t.Fatalf("stderr %q", errOut)
	}
}

func TestExportToFileExitsNetworkWhenTheAPIIsUnreachable(t *testing.T) {
	home := setHome(t)
	saveCreds(t, "http://127.0.0.1:1")
	path := writeOldExport(t, home)
	code, _, errOut := run(t, "export", "-o", path)
	if code != exits.Network {
		t.Fatalf("exit %d, want %d; stderr %q", code, exits.Network, errOut)
	}
	if !strings.Contains(errOut, "Cannot reach") {
		t.Fatalf("stderr %q", errOut)
	}
	data, _ := os.ReadFile(path)
	if string(data) != oldExport {
		t.Fatalf("file now %q", data)
	}
	requireNoTempFiles(t, home)
}

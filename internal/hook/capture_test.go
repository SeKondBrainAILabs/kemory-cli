package hook

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// captureHome points the home directory at a fresh temporary one and clears
// the settings Plan reads. ~/.kemory is deliberately not created, so an id
// that names the directory itself is stored into a home that never logged in.
func captureHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, k := range []string{"KEMORY_CAPTURE_MIN_NEW_TURNS", "KEMORY_CAPTURE_MAX_TURNS", "KEMORY_CAPTURE_NAMESPACE", "KEMORY_CAPTURE_VISIBILITY"} {
		t.Setenv(k, "")
	}
	return home
}

// filesUnder lists every regular file below root, and fails on one that is
// not a file or a directory.
func filesUnder(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// storeOnce stores one turn for id at session end, checks that a repeat Plan
// has nothing left to store, and returns the files that now exist under home.
func storeOnce(t *testing.T, home, id string) []string {
	t.Helper()
	e := Event{SessionID: id, Name: "SessionEnd"}
	turns := []string{"a"}
	c := Plan(e, turns, "codex")
	if c == nil {
		t.Fatalf("id %q: first Plan returned nil", id)
	}
	if err := c.Stored(); err != nil {
		t.Fatalf("id %q: Stored: %v", id, err)
	}
	if again := Plan(e, turns, "codex"); again != nil {
		t.Fatalf("id %q: a repeat Plan after Stored must return nil", id)
	}
	return filesUnder(t, home)
}

func TestPlanKeepsTheStateFileInsideCapturedDir(t *testing.T) {
	backslash, dotBackslash := `a\b`, `..\x`
	wantBackslash, wantDotBackslash := `a\b`, `..\x`
	if runtime.GOOS == "windows" {
		wantBackslash, wantDotBackslash = "a_b", ".._x"
	}
	cases := []struct{ name, id, want string }{
		{"empty", "", "nosession"},
		{"plain", "s1", "s1"},
		{"slash", "a/b", "a_b"},
		{"parent then name", "../x", ".._x"},
		{"dot", ".", "_"},
		{"dot dot", "..", "__"},
		{"three dots", "...", "___"},
		{"space", " ", "_"},
		{"long", strings.Repeat("x", 100), strings.Repeat("x", 64)},
		{"backslash", backslash, wantBackslash},
		{"parent then backslash name", dotBackslash, wantDotBackslash},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := captureHome(t)
			files := storeOnce(t, home, tc.id)
			captured := filepath.Join(home, ".kemory", ".captured")
			want := filepath.Join(captured, tc.want)
			if len(files) != 1 || files[0] != want {
				t.Fatalf("files under HOME = %q, want only %q", files, want)
			}
			for _, dir := range []string{filepath.Join(home, ".kemory"), captured} {
				if info, err := os.Stat(dir); err != nil || !info.IsDir() {
					t.Fatalf("%s must be a directory (stat err=%v)", dir, err)
				}
			}
		})
	}
}

func TestPlanDotSessionDoesNotBlockOtherSessions(t *testing.T) {
	home := captureHome(t)
	storeOnce(t, home, ".")

	e := Event{SessionID: "s1", Name: "SessionEnd"}
	c := Plan(e, []string{"a"}, "codex")
	if c == nil {
		t.Fatal("a session after '.' must still have its turns planned")
	}
	if err := c.Stored(); err != nil {
		t.Fatalf("Stored for s1 after '.': %v", err)
	}
	if Plan(e, []string{"a"}, "codex") != nil {
		t.Fatal("s1 was stored again: its marker was not saved")
	}
}

// sessionIDShapes is every id made of one to three of the tokens that
// matter to a path: empty, dots, separators, a space and a name.
func sessionIDShapes() []string {
	tokens := []string{"", ".", "..", "/", `\`, " ", "a"}
	var ids []string
	for _, a := range tokens {
		ids = append(ids, a)
		for _, b := range tokens {
			ids = append(ids, a+b)
			for _, c := range tokens {
				ids = append(ids, a+b+c)
			}
		}
	}
	return ids
}

func TestSessionIDPathsStayInsideForGeneratedIDs(t *testing.T) {
	ids := sessionIDShapes()
	if len(ids) != 7+49+343 {
		t.Fatalf("generated %d ids", len(ids))
	}
	for _, id := range ids {
		home := captureHome(t)
		captured := filepath.Join(home, ".kemory", ".captured")
		files := storeOnce(t, home, id)
		// The walk checks where the file landed on disk, which a path string
		// alone does not show on Windows.
		if len(files) != 1 || filepath.Dir(files[0]) != captured {
			t.Fatalf("id %q: files under HOME = %q, want one directly in %s", id, files, captured)
		}

		p := CopilotTranscript(home, id)
		if p == "" {
			continue
		}
		sessionState := filepath.Join(home, "session-state")
		if filepath.Dir(filepath.Dir(p)) != sessionState || filepath.Base(filepath.Dir(p)) != id {
			t.Fatalf("id %q: CopilotTranscript = %q, want a path under %s named for the id", id, p, sessionState)
		}
	}
}

func TestCopilotTranscriptRejectsIDsThatAreNotPlainNames(t *testing.T) {
	home := t.TempDir()
	for _, id := range []string{"", ".", "..", "../x", "a/b", `a\b`, `..\x`} {
		if got := CopilotTranscript(home, id); got != "" {
			t.Errorf("CopilotTranscript(%q) = %q, want empty", id, got)
		}
	}
	for _, id := range []string{"c7", "..x", strings.Repeat("y", 100)} {
		want := filepath.Join(home, "session-state", id, "events.jsonl")
		if got := CopilotTranscript(home, id); got != want {
			t.Errorf("CopilotTranscript(%q) = %q, want %q", id, got, want)
		}
	}
}

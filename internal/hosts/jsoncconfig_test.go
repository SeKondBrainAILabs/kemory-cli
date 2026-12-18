package hosts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const zedSettings = `// Zed settings
//
// For information on how to configure Zed, see the Zed
// documentation: https://zed.dev/docs/configuring-zed
{
  "theme": "One Dark", // the theme
  "proxy": "http://localhost:8080",
  /* fonts */
  "buffer_font_size": 15,
  "languages": { "Go": { "tab_size": 4, }, },
}
`

func TestZedKeepsCommentsAndOtherSettings(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	if !strings.HasSuffix(path, "settings.json") {
		t.Fatalf("path: %s", path)
	}
	writeTestFile(t, path, zedSettings)
	if err := WriteEntry("zed", path, "kemory", LaunchFor("prod")); err != nil {
		t.Fatal(err)
	}
	got := read(t, path)
	for _, want := range []string{"// Zed settings", "// the theme", "/* fonts */", `"proxy": "http://localhost:8080"`, `"tab_size": 4, }`} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
	if names := KemoryEntries("zed", path); len(names) != 1 || names[0] != "kemory" {
		t.Fatalf("entries: %v\n%s", names, got)
	}
	if c := EntryCommand("zed", path, "kemory"); c != "kemory" {
		t.Fatalf("command: %q", c)
	}

	// A second write replaces the entry in place.
	if err := WriteEntry("zed", path, "kemory", Launch{Command: "/opt/kemory", Args: []string{"mcp", "serve"}}); err != nil {
		t.Fatal(err)
	}
	if again := read(t, path); strings.Count(again, `"kemory"`) != 1 || !strings.Contains(again, "/opt/kemory") {
		t.Fatalf("replace:\n%s", again)
	}

	// Removing it leaves the user's file, comments and all.
	if err := RemoveEntries("zed", path, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	left := read(t, path)
	if strings.Contains(left, "kemory") || !strings.Contains(left, "// the theme") {
		t.Fatalf("after remove:\n%s", left)
	}
}

func TestZedAddsBesideOtherContextServers(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	writeTestFile(t, path, `{
  // servers
  "context_servers": {
    "github": { "command": "gh-mcp", "args": [], },
  },
}`)
	if err := WriteEntry("zed", path, "kemory", LaunchFor("prod")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveEntries("zed", path, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	got := read(t, path)
	if !strings.Contains(got, `"github"`) || strings.Contains(got, "kemory") || !strings.Contains(got, "// servers") {
		t.Fatalf("got:\n%s", got)
	}
	if _, err := decodeJSONC(got); err != nil {
		t.Fatalf("left invalid JSONC:\n%s", got)
	}
}

func TestZedRemovingTheLastServerDropsTheCommaBeforeIt(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	writeTestFile(t, path, `{
  "context_servers": {
    "github": { "command": "gh-mcp" },
    "kemory": { "command": "kemory" }
  }
}`)
	if err := RemoveEntries("zed", path, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	want := `{
  "context_servers": {
    "github": { "command": "gh-mcp" }
  }
}`
	if got := read(t, path); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestZedAcceptsTrailingCommaBeforeArrayEnd(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	const before = `{
  "theme": "One Dark",
  "wrap_guides": [80, 100, // the guides
  ],
}
`
	writeTestFile(t, path, before)
	if err := WriteEntry("zed", path, "kemory", LaunchFor("prod")); err != nil {
		t.Fatalf("refused a trailing comma before ]: %v", err)
	}
	got := read(t, path)
	if !strings.Contains(got, `"wrap_guides": [80, 100, // the guides
  ]`) || !strings.Contains(got, `"theme": "One Dark"`) {
		t.Fatalf("changed the array or the settings around it:\n%s", got)
	}
	if names := KemoryEntries("zed", path); len(names) != 1 || names[0] != "kemory" {
		t.Fatalf("entries: %v\n%s", names, got)
	}
}

func TestZedRefusesAFileItCannotRead(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	writeTestFile(t, path, `{ "theme": `)
	if err := WriteEntry("zed", path, "kemory", LaunchFor("prod")); err == nil {
		t.Fatal("wrote into a broken file")
	}
	if read(t, path) != `{ "theme": ` {
		t.Fatal("changed a broken file")
	}
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestZedRemovingTheLastServerKeepsAFileWithOtherSettings(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	writeTestFile(t, path, `{
  "theme": "One Dark",
  "context_servers": {
    "kemory": { "command": "kemory" }
  }
}`)
	if err := RemoveEntries("zed", path, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	got := read(t, path)
	if !strings.Contains(got, `"theme": "One Dark"`) || strings.Contains(got, "kemory") {
		t.Fatalf("after remove:\n%s", got)
	}
}

func TestZedRemovingTheLastServerKeepsAFileWithOnlyAComment(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	writeTestFile(t, path, `// my notes
{
  "context_servers": {
    "kemory": { "command": "kemory" }
  }
}`)
	if err := RemoveEntries("zed", path, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	got := read(t, path)
	if !strings.Contains(got, "// my notes") || strings.Contains(got, "kemory") {
		t.Fatalf("after remove:\n%s", got)
	}
}

func TestZedRemovingTheLastServerDeletesAFileThatHeldOnlyIt(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	writeTestFile(t, path, `{
  "context_servers": {
    "kemory": { "command": "kemory" }
  }
}`)
	if err := RemoveEntries("zed", path, []string{"kemory"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
}

func TestZedEditsAroundEscapedQuotesAndCommentMarkersInStrings(t *testing.T) {
	rows := []struct {
		name  string
		input string
		keeps []string
		// servers are the members context_servers must hold after the write.
		servers []string
	}{
		{
			name:  "escaped quote in a root key and value",
			input: "{\n  \"a\\\"b\": 1,\n  \"theme\": \"say \\\"hi\\\" \\\\\"\n}",
			keeps: []string{`"a\"b": 1`, `"theme": "say \"hi\" \\"`},
		},
		{
			name:    "escaped quote and a brace inside a string in an existing servers object",
			input:   "{\n  \"context_servers\": {\n    \"gh\\\"x\": { \"command\": \"a\\\"}b\" }\n  }\n}",
			keeps:   []string{`"gh\"x": { "command": "a\"}b" }`},
			servers: []string{`gh"x`, "kemory"},
		},
		{
			name:  "string ending in an escaped backslash",
			input: `{ "path": "C:\\", "x": 1 }`,
			keeps: []string{`"path": "C:\\", "x": 1 }`},
		},
		{
			name:  "comment markers and braces inside a string",
			input: `{ "t": "}{ // /* " }`,
			keeps: []string{`"t": "}{ // /* " }`},
		},
		{
			// Pinned as it is today: the comment runs to the end of the text.
			name:  "unclosed block comment after the root object",
			input: `{ "theme": 1 } /* oops`,
			keeps: []string{`"theme": 1 } /* oops`},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			setHome(t)
			path := ResolveConfig("zed")
			writeTestFile(t, path, row.input)
			if err := WriteEntry("zed", path, "kemory", LaunchFor("prod")); err != nil {
				t.Fatalf("write: %v", err)
			}
			got := read(t, path)
			if names := KemoryEntries("zed", path); len(names) != 1 || names[0] != "kemory" {
				t.Fatalf("entries: %v\n%s", names, got)
			}
			for _, keep := range row.keeps {
				if !strings.Contains(got, keep) {
					t.Fatalf("lost %q:\n%s", keep, got)
				}
			}
			doc, err := decodeJSONC(got)
			if err != nil {
				t.Fatalf("result does not decode: %v\n%s", err, got)
			}
			servers := jsoncServers(doc, "context_servers")
			if _, ok := servers["kemory"]; !ok {
				t.Fatalf("kemory is not in context_servers:\n%s", got)
			}
			for _, name := range row.servers {
				if _, ok := servers[name]; !ok {
					t.Fatalf("context_servers lacks %q:\n%s", name, got)
				}
			}

			if err := RemoveEntries("zed", path, []string{"kemory"}); err != nil {
				t.Fatalf("remove: %v", err)
			}
			got = read(t, path)
			if strings.Contains(got, "kemory") {
				t.Fatalf("kemory left after remove:\n%s", got)
			}
			for _, keep := range row.keeps {
				if !strings.Contains(got, keep) {
					t.Fatalf("remove lost %q:\n%s", keep, got)
				}
			}
			if _, err := decodeJSONC(got); err != nil {
				t.Fatalf("removed result does not decode: %v\n%s", err, got)
			}
		})
	}
}

func TestZedRefusesMalformedSettingsAndLeavesThemUnchanged(t *testing.T) {
	rows := []struct{ name, input string }{
		{"unclosed block comment inside the object", `{ "theme": 1 /* oops`},
		{"unterminated string", `{ "theme": "One Dark }`},
		{"invalid escape", `{ "theme": "\q" }`},
		{"raw tab inside a string", "{ \"theme\": \"a\tb\" }"},
		{"truncated value", `{ "theme": `},
		{"truncated object after a comma", `{ "theme": 1,`},
		{"truncated array", `{ "g": [80, `},
		{"truncated nested servers object", `{ "context_servers": { "gh": {`},
		{"unquoted key", `{ a: 1 }`},
	}
	check := func(t *testing.T, what string, err error) {
		t.Helper()
		if err == nil || !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "is not valid JSON") {
			t.Fatalf("%s: want an invalid-config error saying %q, got %v", what, "is not valid JSON", err)
		}
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			setHome(t)
			path := ResolveConfig("zed")
			writeTestFile(t, path, row.input)
			check(t, "write", WriteEntry("zed", path, "kemory", LaunchFor("prod")))
			if got := read(t, path); got != row.input {
				t.Fatalf("write changed the file:\n%q", got)
			}
			check(t, "remove", RemoveEntries("zed", path, []string{"kemory"}))
			if got := read(t, path); got != row.input {
				t.Fatalf("remove changed the file:\n%q", got)
			}
		})
	}
}

func TestJSONCObjectScansMalformedText(t *testing.T) {
	bad := []struct{ name, text string }{
		{"unclosed block comment inside the object", `{ "theme": 1 /* oops`},
		{"unterminated string", `{ "theme": "One`},
		{"invalid escape", `{ "theme": "\q" }`},
		{"value at end of text", `{ "theme": `},
		{"array at end of text", `{ "g": [80, `},
		{"bad value inside an array", `{ "g": [{ "a" ] }`},
		{"object at end of text", `{ "theme": 1,`},
		{"key not a string", `{ a: 1 }`},
		{"no colon", `{ "a" 1 }`},
		{"empty text", ``},
		{"root not an object", `[1]`},
	}
	for _, row := range bad {
		t.Run(row.name, func(t *testing.T) {
			if _, _, _, err := jsoncObject(row.text, "context_servers"); !errors.Is(err, errJSONC) {
				t.Fatalf("jsoncObject(%q) error = %v, want errJSONC", row.text, err)
			}
		})
	}

	t.Run("a lone comma is an empty object", func(t *testing.T) {
		root, _, _, err := jsoncObject(`{,}`, "context_servers")
		if err != nil || len(root) != 0 {
			t.Fatalf("members %v, error %v", root, err)
		}
	})
	t.Run("an escaped quote is part of a key", func(t *testing.T) {
		root, _, _, err := jsoncObject(`{ "a\"b": 1 }`, "context_servers")
		if err != nil || len(root) != 1 || root[0].name != `a"b` {
			t.Fatalf("members %v, error %v", root, err)
		}
	})
}

func TestZedRefusesContextServersThatIsNotAnObject(t *testing.T) {
	for name, body := range map[string]string{
		"array":  `{"context_servers": []}`,
		"string": `{"context_servers": "x"}`,
		"null":   `{"context_servers": null}`,
	} {
		t.Run(name, func(t *testing.T) {
			setHome(t)
			path := ResolveConfig("zed")
			writeTestFile(t, path, body)
			err := WriteEntry("zed", path, "kemory", LaunchFor("prod"))
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("got %v", err)
			}
			if !strings.Contains(err.Error(), "has a context_servers that is not a JSON object") {
				t.Fatalf("got %v", err)
			}
			if read(t, path) != body {
				t.Fatal("the file was changed")
			}
		})
	}
}

// The error is not wrapped in ErrInvalidConfig, so these tests match the text.
func TestZedWriteRefusesDuplicateKeys(t *testing.T) {
	for name, body := range map[string]string{
		"duplicate context_servers": `{"context_servers": {}, "context_servers": {"other": {"command": "o"}}}`,
		"duplicate server":          `{"context_servers": {"kemory": {"command": "a"}, "kemory": {"command": "b"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			setHome(t)
			path := ResolveConfig("zed")
			writeTestFile(t, path, body)
			err := WriteEntry("zed", path, "kemory", LaunchFor("prod"))
			if err == nil || !strings.Contains(err.Error(), "kemory could not edit it safely") {
				t.Fatalf("got %v", err)
			}
			if read(t, path) != body {
				t.Fatal("the file was changed")
			}
		})
	}
}

func TestZedRemovalRefusesDuplicateKeys(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	const body = `{"context_servers": {"kemory": {"command": "a"}}, "context_servers": {"kemory": {"command": "b"}}}`
	writeTestFile(t, path, body)
	err := RemoveEntries("zed", path, []string{"kemory"})
	if err == nil || !strings.Contains(err.Error(), "kemory could not edit it safely") {
		t.Fatalf("got %v", err)
	}
	if read(t, path) != body {
		t.Fatal("the file was changed")
	}
}

// A fix to the cut will change this case: the file is valid, and kemory
// refuses it today.
func TestZedRemovalRefusesACutThatWouldBreakTheFile(t *testing.T) {
	setHome(t)
	path := ResolveConfig("zed")
	const body = "{\n  \"context_servers\": { // mine\n    \"kemory\": {\"command\": \"x\"}}\n}\n"
	writeTestFile(t, path, body)
	err := RemoveEntries("zed", path, []string{"kemory"})
	if err == nil || !strings.Contains(err.Error(), "kemory could not edit it safely") {
		t.Fatalf("got %v", err)
	}
	if read(t, path) != body {
		t.Fatal("the file was changed")
	}
}

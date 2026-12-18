package residency

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func refusalBody(api, dashboard string) []byte {
	hosts := "null"
	if api != "" || dashboard != "" {
		hosts = `{"api": "` + api + `", "dashboard": "` + dashboard + `"}`
	}
	return []byte(`{"detail": {"code": "ORG_WRONG_RESIDENCY_CELL", "this_cell": "zurich", "target_hosts": ` + hosts + `}}`)
}

func TestOnlyTheExactRefusalCounts(t *testing.T) {
	if ParseRefusal(401, refusalBody("", "")) != nil {
		t.Fatal("non-403 parsed as refusal")
	}
	for _, c := range []struct{ name, body string }{
		{"plain detail", `{"detail": "Forbidden"}`},
		{"other code", `{"detail": {"code": "OTHER"}}`},
		{"not json", `not json`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if ParseRefusal(403, []byte(c.body)) != nil {
				t.Fatalf("plain 403 parsed as refusal: %s", c.body)
			}
		})
	}
	r := ParseRefusal(403, refusalBody("", ""))
	if r == nil || r.ThisCell != "zurich" || r.TargetAPI != "" {
		t.Fatalf("refusal without targets: %+v", r)
	}
}

func TestAllowlistedTargetIsKeptAndNormalized(t *testing.T) {
	r := ParseRefusal(403, refusalBody("https://API.kemory.in.sekondbrain.ai/", "https://kemory.in.sekondbrain.ai"))
	if r.TargetAPI != "https://api.kemory.in.sekondbrain.ai" || r.TargetDashboard != "https://kemory.in.sekondbrain.ai" {
		t.Fatalf("targets: %+v", r)
	}
}

func TestUnsafeTargetsAreDropped(t *testing.T) {
	for _, c := range []struct{ name, api string }{
		{"http", "http://api.kemory.in.sekondbrain.ai"},
		{"port", "https://api.kemory.in.sekondbrain.ai:8443"},
		{"userinfo", "https://user@api.kemory.in.sekondbrain.ai"},
		{"path", "https://api.kemory.in.sekondbrain.ai/path"},
		{"query", "https://api.kemory.in.sekondbrain.ai/?q=1"},
		{"foreign host", "https://evil.example.com"},
		{"suffix host", "https://api.kemory.in.sekondbrain.ai.evil.com"},
		{"fragment", "https://api.kemory.in.sekondbrain.ai/#frag"},
		{"invalid port", "https://api.kemory.in.sekondbrain.ai:99999"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if r := ParseRefusal(403, refusalBody(c.api, "https://evil.example.com")); r.TargetAPI != "" || r.TargetDashboard != "" {
				t.Fatalf("unsafe target kept for %s: %+v", c.api, r)
			}
		})
	}
}

func TestCandidateHosts(t *testing.T) {
	zurich, mumbai := KnownCellAPIHosts["zurich"], KnownCellAPIHosts["mumbai"]
	got := CandidateHosts(&Refusal{ThisCell: "zurich", TargetAPI: mumbai}, zurich)
	if len(got) != 1 || got[0] != mumbai {
		t.Fatalf("server target should be the only candidate: %v", got)
	}
	got = CandidateHosts(&Refusal{ThisCell: "zurich"}, zurich+"/")
	if len(got) != 1 || got[0] != mumbai {
		t.Fatalf("without a target, every other cell: %v", got)
	}
	// The refusing cell is excluded by name even when the client was elsewhere.
	got = CandidateHosts(&Refusal{ThisCell: "mumbai"}, "https://kemory.example.com")
	if len(got) != 1 || got[0] != zurich {
		t.Fatalf("refusing cell must be excluded by name: %v", got)
	}
}

func TestWrongRegionMessageListsCellsWhenTheTargetIsUnknown(t *testing.T) {
	msg := WrongRegionMessage(&Refusal{ThisCell: "zurich"}, "https://api.kemory.s9n.ai")
	if !strings.Contains(msg, "mumbai: https://api.kemory.in.sekondbrain.ai") || !strings.Contains(msg, "KEMORY_URL") {
		t.Fatalf("message: %s", msg)
	}
}

func TestSelectionOverridesDiscovery(t *testing.T) {
	if SelectionOverridesDiscovery("", "org") || SelectionOverridesDiscovery("org", "org") {
		t.Fatal("no selection, or selecting the token org, must not override")
	}
	if !SelectionOverridesDiscovery("other", "org") {
		t.Fatal("a different selected org must override")
	}
}

func discoveryServer(t *testing.T, cellBody, directoryBody string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/residency/cell":
			if r.Header.Get("Authorization") != "Bearer t" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(cellBody))
		case "/.well-known/kemory-cells":
			if directoryBody == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Write([]byte(directoryBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestDiscoverHomeCellNeverFetchesTheCellDirectory(t *testing.T) {
	var directoryRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/residency/cell":
			w.Write([]byte(`{"is_home_cell": false, "cell_hosts": {"api": "https://new.example.com"}}`))
		case "/.well-known/kemory-cells":
			directoryRequests.Add(1)
			w.Write([]byte(`{"cells": {"new": {"api": "https://new.example.com"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if got := DiscoverHomeCell(srv.URL, http.Header{}); got != "" {
		t.Fatalf("got %q, want no move", got)
	}
	if n := directoryRequests.Load(); n != 0 {
		t.Fatalf("discovery asked for the cell directory %d time(s), want 0", n)
	}
}

func TestDiscoverHomeCell(t *testing.T) {
	headers := http.Header{"Authorization": {"Bearer t"}}
	cases := []struct {
		name, cell, directory, want string
	}{
		{"home cell", `{"is_home_cell": true}`, "", ""},
		{"allowlisted other cell", `{"is_home_cell": false, "cell_hosts": {"api": "https://api.kemory.in.sekondbrain.ai"}}`, "", "https://api.kemory.in.sekondbrain.ai"},
		{"unknown host", `{"is_home_cell": false, "cell_hosts": {"api": "https://new.example.com"}}`, "", ""},
		{"host from the cell directory", `{"is_home_cell": false, "cell_hosts": {"api": "https://new.example.com"}}`, `{"cells": {"new": {"api": "https://new.example.com"}}}`, ""},
		{"malformed", `{"is_home_cell": false, "cell_hosts": {"api": "http://api.kemory.in.sekondbrain.ai"}}`, "", ""},
		{"missing flag", `{}`, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := discoveryServer(t, c.cell, c.directory)
			defer srv.Close()
			if got := DiscoverHomeCell(srv.URL, headers); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
	srv := discoveryServer(t, "", "")
	defer srv.Close()
	if got := DiscoverHomeCell(srv.URL, http.Header{}); got != "" {
		t.Fatalf("a 401 must mean stay put, got %q", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiscoverHomeCellIgnoresAnAnswerNamingTheHostItAsked(t *testing.T) {
	asked := KnownCellAPIHosts["mumbai"]
	old := HTTPClient
	t.Cleanup(func() { HTTPClient = old })
	c := *old
	c.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.WriteString(`{"is_home_cell": false, "cell_hosts": {"api": "` + asked + `"}}`)
		return rec.Result(), nil
	})
	HTTPClient = &c
	for _, base := range []string{asked, asked + "/"} {
		if got := DiscoverHomeCell(base, http.Header{}); got != "" {
			t.Fatalf("base %q: got %q, want no move to the host that was asked", base, got)
		}
	}
}

func TestPickCell(t *testing.T) {
	zurich, mumbai := KnownCellAPIHosts["zurich"], KnownCellAPIHosts["mumbai"]
	tests := []struct {
		name        string
		refusal     *Refusal
		current     string
		answering   string // the only host answers reports true for
		want        string
		wantAnswers []string
	}{
		{"a named target is trusted without a probe", &Refusal{ThisCell: "zurich", TargetAPI: mumbai}, zurich, "", mumbai, nil},
		{"without a target the other cell must answer", &Refusal{ThisCell: "zurich"}, zurich, mumbai, mumbai, []string{mumbai}},
		{"nothing answers", &Refusal{ThisCell: "zurich"}, zurich, "", "", []string{mumbai}},
		{"a self-hosted URL is never rewritten", &Refusal{ThisCell: "zurich", TargetAPI: mumbai}, "https://kemory.example.com", "", "", nil},
		{"a trailing slash on the current URL does not matter", &Refusal{ThisCell: "zurich", TargetAPI: mumbai}, zurich + "/", "", mumbai, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked []string
			got := PickCell(tt.refusal, tt.current, func(host string) bool {
				asked = append(asked, host)
				return host == tt.answering
			})
			if got != tt.want {
				t.Fatalf("PickCell = %q, want %q", got, tt.want)
			}
			if strings.Join(asked, ",") != strings.Join(tt.wantAnswers, ",") {
				t.Fatalf("answers called with %v, want %v", asked, tt.wantAnswers)
			}
		})
	}
}

package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SeKondBrainAILabs/kemory-cli/internal/exits"
)

// A 429 from the issuer throttles the client; it does not reject the refresh
// token. Like a 5xx, it must not be reported as "not logged in": running
// `kemory login` against a throttling issuer cannot help, and the saved
// session is still good once the limit lifts.
func TestIssuerRateLimitOnRefreshIsNotReportedAsLoggedOut(t *testing.T) {
	setHome(t)
	noSleep(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("Too Many Requests"))
	}))
	defer srv.Close()
	saveCreds(t, srv.URL, 0)
	c, err := ValidCredentials("prod", false)
	if c == nil && err == nil {
		t.Fatal("issuer 429: ValidCredentials returned (nil, nil), which callers report as \"not logged in\"")
	}
	if got := exits.Code(err); got != exits.Network {
		t.Fatalf("issuer 429: exit code = %d, want %d (%v)", got, exits.Network, err)
	}
}

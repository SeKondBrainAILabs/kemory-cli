package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The tables below carry the redaction cases of the Kemory plugin's test suite
// (test/test_hooks.py in kemory-plugin at commit d7f8e2da, plus the BEARER
// cases from commit 9751203c, the quoted-value cases from commit 900dd20, the
// Authorization: Token cases from commit 9fb7855, the -u and --user cases from
// commit f18ae8e, their nested-JSON cases from commit 1802ea1 and the Go ':='
// cases from commit 16c48e6 without its passphrase and PASS names), so a change
// to one copy of the patterns that the other does not follow fails here.
// Credential shaped values are built by concatenation, so the source holds no
// complete key literal.

// wantRedacted fails unless in comes back with a placeholder and none of the
// fragments that must be gone.
func wantRedacted(t *testing.T, in string, gone ...string) {
	t.Helper()
	got := Redact(in)
	if !strings.Contains(got, placeholder) {
		t.Errorf("Redact(%q) = %q, want a %s", in, got, placeholder)
	}
	for _, g := range gone {
		if strings.Contains(got, g) {
			t.Errorf("Redact(%q) = %q, still holds %q", in, got, g)
		}
	}
}

// Fake vendor and project keys, built by concatenation.
var (
	awsSecret = "wJalrXUtnFEMI/K7MDENG/" + "bPxRfiCYEXAMPLEKEY"
	skKeys    = []string{
		"sk-ant-" + "api03-" + strings.Repeat("Ab1", 30) + "-xyzAA",
		"sk-proj-" + strings.Repeat("Q7x", 20),
		"sk-" + "svcacct-" + strings.Repeat("Zz9_", 10),
		"sk-" + strings.Repeat("A1b2", 5) + "-tail_" + strings.Repeat("B", 8),
	}
	vendorKeys = []string{
		"github_pat_" + "A1b2C3d4E5f6G7h8I9j0K1" + "_" + strings.Repeat("x9Y", 20),
		"sk_live_" + "51H" + strings.Repeat("q", 30),
		"rk_live_" + strings.Repeat("R7", 15),
		"sk_test_" + strings.Repeat("4eC", 10),
		"rk_test_" + strings.Repeat("Tt9", 10),
		"AIza" + "SyA" + strings.Repeat("b_-9", 8),
		"glpat-" + "abcdefghij1234567890",
	}
)

// A quoted key has its closing quote between the keyword and the
// separator. The fourth line is JSON-escaped text.
var quotedKeySecrets = []struct{ in, value string }{
	{`{"api_key": "kmy_live_9f8e7d6c5b4a3210"}`, "kmy_live_9f8e7d6c5b4a3210"},
	{`{"password": "Tr0ub4dor-and-3"}`, "Tr0ub4dor-and-3"},
	{`'access_token': 'q8Zr2LmN0pX4vB7cW1'`, "q8Zr2LmN0pX4vB7cW1"},
	{`{\"api_key\": \"kmy_live_9f8e7d6c5b4a3210\"}`, "kmy_live_9f8e7d6c5b4a3210"},
	{`"db_password" : "Tr0ub4dor-and-3"`, "Tr0ub4dor-and-3"},
}

// '=>' assigns in PHP arrays, Ruby hashes (symbol and string keys, and
// Hash#inspect output with no spaces) and Perl's fat comma. The last line
// is JSON-escaped text.
var fatArrowSecrets = []struct{ in, value string }{
	{`$db = ['password' => 'Tr0ub4dor-and-3'];`, "Tr0ub4dor-and-3"},
	{`{ :api_key => "kmy_live_9f8e7d6c5b4a3210" }`, "kmy_live_9f8e7d6c5b4a3210"},
	{`{"access_token"=>"q8Zr2LmN0pX4vB7cW1"}`, "q8Zr2LmN0pX4vB7cW1"},
	{"password => hunter2supersecret", "hunter2supersecret"},
	{`{\"secret\" => \"q8Zr2LmN0pX4vB7cW1\"}`, "q8Zr2LmN0pX4vB7cW1"},
}

// Environment-style names that end in KEY, and passwords in URLs.
var envAndURLSecrets = []struct{ in, value string }{
	{"export AWS_SECRET_ACCESS_KEY=" + awsSecret, awsSecret},
	{"DATABASE_URL=postgres://app:" + "S3cretPassw0rd@db.internal:5432/app", "S3cretPassw0rd"},
	{"SECRET_KEY=" + "django-insecure-" + "abcdef123", "django-insecure-abcdef123"},
	{"JWT_SECRET_SIGNING_KEY=" + "abcdef" + "123456", "abcdef123456"},
	{"PRIVATE_KEY=" + "0xabcdef" + "0123456789", "0xabcdef0123456789"},
	{"AccountName=x;AccountKey=" + "abc123" + "def456==;", "abc123def456"},
	{"redis://:" + "hunter2pass@cache:6379/0", "hunter2pass"},
	{"postgres://app:p@ss@db/app", "p@ss"},
	{"postgres://user@myserver:" + "S3cretPassw0rd" + "@myserver.postgres.database.azure.com:5432/db", "S3cretPassw0rd"},
	{"https://me@example.com:" + "ghtoken123456@git.example.com/repo.git", "ghtoken123456"},
	{`{"aws_secret_access_key": "` + awsSecret + `"}`, awsSecret},
}

func TestRedactRemovesSecretShapes(t *testing.T) {
	type secretCase struct {
		name, in string
		gone     []string
	}
	var cases []secretCase

	for _, in := range []string{
		"export GH_TOKEN=ghp_AAAAAAAAAAAAAAAAAAAAAAAA",
		`api_key="sk-abcdefghij1234567890"`,
		"password: hunter2supersecret",
		"AKIAIOSFODNN7EXAMPLE",
		"xoxb-1234567890-abcdefghij",
		// Plain keys, one after a space and one glued to a word.
		"my key is " + "sk-" + "abcdefghij1234567890",
		"url ?q=key%3D" + "sk-" + "abcdefghij1234567890",
	} {
		cases = append(cases, secretCase{name: "secret " + in, in: in})
	}

	for _, key := range skKeys {
		cases = append(cases, secretCase{"dashed sk key " + key[:8], "my key is " + key + " and the call 401s", []string{key[len(key)-12:]}})
	}

	for _, key := range vendorKeys {
		cases = append(cases, secretCase{"vendor key " + key[:8], "my key is " + key + " and the call 401s", []string{key[len(key)-12:], key}})
		// A JSON-escaped paste puts a literal backslash and a letter, or four
		// hex digits, right before the key; the last one is lowercase.
		for _, escape := range []string{`\n`, `\t`, `\u003c`} {
			cases = append(cases, secretCase{"vendor key " + key[:8] + " after " + escape, `{"env": "A=1` + escape + key + `"}`, []string{key[len(key)-12:]}})
		}
	}
	for _, escape := range []string{"%3D", "%3d"} {
		cases = append(cases, secretCase{"stripe key after " + escape, "url ?q=key" + escape + vendorKeys[1], []string{vendorKeys[1][len(vendorKeys[1])-12:]}})
	}

	for _, c := range quotedKeySecrets {
		cases = append(cases, secretCase{"quoted key " + c.in, c.in, []string{c.value}})
	}

	for _, c := range fatArrowSecrets {
		cases = append(cases, secretCase{"fat arrow " + c.in, c.in, []string{c.value}})
	}

	for _, c := range envAndURLSecrets {
		cases = append(cases, secretCase{"env or url " + c.in, c.in, []string{c.value}})
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { wantRedacted(t, c.in, c.gone...) })
	}
}

func TestRedactKeepsProse(t *testing.T) {
	for _, in := range []string{
		"the token expired yesterday, please regenerate",
		"our secret sauce is caching",
		"add a password field to the signup form",
		"why does the api_key check fail on staging",
		"multi-task-learning-pipeline-tuning",
		"check the disk-space-monitoring-dashboard",
		`the "password" field is required`,
		`set "token": null in the config`,
		"we need a token for this",
		// Shapes the URL password and SECRET...KEY patterns must leave alone.
		"ssh://git@github.com:22/org/repo",
		"git@github.com:org/repo.git",
		"see http://example.com:8080/path@v2",
		"https://user@host/path",
		"mailto:someone@example.com",
		"http://localhost:3000?email=a@b.com",
		"the secret key is stored in vault",
		"secret_keyboard=abcdefgh",
		"the private key is in ~/.ssh",
		// Vendor key prefixes in ordinary identifiers and prose.
		"risk_test_validateEverythingHere",
		"export GITHUB_PAT_ROTATION_REMINDER_DAYS=30",
		"github_pat_expiry_warning_threshold",
		"the Stripe sk_live_ key goes in the vault",
		"task_test_" + "abcdefghijklmnopqrstuvwxyz",
		"RK_LIVE_" + "RESTRICTEDKEYFORWEBHOOKS",
		"bearer tokens expire after an hour",
		// The Basic scheme as a word, a placeholder or code that builds the
		// header: no credential follows.
		"use Basic auth over HTTPS only",
		"the basic authorization flow is deprecated",
		"Authorization: Basic or Bearer?",
		"Authorization: Basic $CREDS",
		"authentication, authorization, basic accounting",
		"Authorization: Basic\nSomething happened here",
		"Authorization: Basic <credentials>",
		`headers={"Authorization": f"Basic {token}"}`,
		`req.Header.Set("Authorization", "Basic "+creds)`,
		"The Authorization: Basic header contains the user",
		"Authorization: Basic authentication is weak",
		"Authorization: Basic Authentication is weak",
		"Authorization: Basic YOUR_CREDENTIALS_HERE",
		// A letter right before the name makes it part of another word. U+017F
		// and U+212A count as letters for Python's case-insensitive [a-z].
		"xauthorization: basic " + "ZGVwbG95" + "OnMzY3JldFBhc3N3b3Jk",
		"\u017fauthorization: basic " + "ZGVwbG95" + "OnMzY3JldFBhc3N3b3Jk",
		"\u212aauthorization: basic " + "ZGVwbG95" + "OnMzY3JldFBhc3N3b3Jk",
	} {
		t.Run(in, func(t *testing.T) {
			if got := Redact(in); got != in {
				t.Errorf("Redact(%q) = %q, want it unchanged", in, got)
			}
		})
	}
}

func TestRedactKeepsURLUserAndHost(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{
			"DATABASE_URL=postgres://app:" + "S3cretPassw0rd@db.internal:5432/app",
			"DATABASE_URL=postgres://app:[REDACTED]@db.internal:5432/app",
		},
		{"redis://:" + "hunter2pass@cache:6379/0", "redis://:[REDACTED]@cache:6379/0"},
		{"postgres://app:p@ss@db/app", "postgres://app:[REDACTED]@db/app"},
		// The user name has an @ in it.
		{
			"postgres://user@myserver:" + "S3cretPassw0rd" + "@myserver.postgres.database.azure.com:5432/db",
			"postgres://user@myserver:[REDACTED]@myserver.postgres.database.azure.com:5432/db",
		},
		{
			"https://me@example.com:" + "ghtoken123456@git.example.com/repo.git",
			"https://me@example.com:[REDACTED]@git.example.com/repo.git",
		},
	} {
		t.Run(c.in, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// A dashed sk- name followed by a secret another pattern catches: the name
// must not hide that secret.
func TestRedactDashedSkNameDoesNotHideTheSecretAfterIt(t *testing.T) {
	for _, c := range []struct{ in, gone string }{
		{"sk-prod-db-" + "password: " + "hunter2hunter2", "hunter2hunter2"},
		{"export SK-STAGING-" + "API_TOKEN=" + "abcdef123456", "abcdef123456"},
		{"sk-" + strings.Repeat("a", 16) + "-token=" + "supersecretvalue", "supersecretvalue"},
		{"sk-" + "build-cache-key-" + "eyJ" + strings.Repeat("h", 12) + "." + strings.Repeat("p", 12) + "." + strings.Repeat("SIG", 4), strings.Repeat("SIG", 4)},
		{"sk-" + "deploy-host-ssh-key" + "-----BEGIN RSA " + "PRIVATE KEY-----", "PRIVATE KEY-----"},
		{"sk-proj-" + strings.Repeat("Q7x", 5) + "sk-" + strings.Repeat("A", 16) + "_" + strings.Repeat("TAIL", 3), strings.Repeat("TAIL", 3)},
	} {
		t.Run(c.in[:16], func(t *testing.T) { wantRedacted(t, c.in, c.gone) })
	}
}

// A vendor key pattern must not swallow, or be swallowed by, a following
// password= assignment.
func TestRedactVendorKeyDoesNotHideTheSecretAfterIt(t *testing.T) {
	wantRedacted(t, "glpat-"+strings.Repeat("x", 20)+"-password="+"hunter2hunter2",
		"hunter2hunter2", strings.Repeat("x", 20))
}

// A bearer token is RFC 6750's b64token: letters, digits and - . _ ~ + /,
// then optional '=' padding. Base64-encoded opaque tokens use '+', '/' and
// '='. Redact must hide the whole token, not stop at the first '+' or '/'
// and leave the rest of the credential in the stored text.
func TestRedactHidesTheWholeBearerToken(t *testing.T) {
	for _, token := range []string{
		"abcdEFGH/ijklMNOPqrstUVWXyz012345==",
		"abcdEFGH+ijklMNOPqrstUVWXyz012345",
		"abcdEFGH~ijklMNOPqrstUVWXyz012345",
	} {
		t.Run(token, func(t *testing.T) {
			in := "curl -H 'Authorization: Bearer " + token + "' https://api.example.com"
			got := Redact(in)
			if strings.Contains(got, "ijklMNOP") {
				t.Errorf("Redact(%q) = %q, part of the token is left", in, got)
			}
		})
	}
}

// Every character of the b64token alphabet must be part of the match, early
// in the token and late in it.
func TestRedactHidesEachBearerTokenCharacter(t *testing.T) {
	base := "Ab3dEf6hIj" + "KlMn0pQr5tUv"
	for _, ch := range "+/~=-._" {
		for _, p := range []int{2, 12} {
			token := base[:p] + string(ch) + base[p+1:]
			t.Run(token, func(t *testing.T) {
				wantRedacted(t, "Authorization: Bearer "+token, token[len(token)-10:])
			})
		}
	}
}

// A bearer token's '/' and '=' must not let it win the leftmost match over a
// keyword assignment right after it and leave that value in the text.
func TestRedactBearerTokenDoesNotHideTheSecretAfterIt(t *testing.T) {
	for _, c := range []struct{ in, gone string }{
		{"Bearer abcdefgh/" + "token=se:" + "cretvalue", "cretvalue"},
		{"Bearer abcdefgh/" + "secret=ab:" + "cdefghijkl", "cdefghijkl"},
		{"Bearer " + "password=" + "abc:defghi", "defghi"},
		{"Authorization: Bearer " + "abc/DEF+ghi/JKL" + "mnopqrstuv==", "JKLmnopqrstuv"},
	} {
		t.Run(c.in, func(t *testing.T) { wantRedacted(t, c.in, c.gone) })
	}
}

// Fake key material only: the repo is public.
var keyBody = []string{"MIIEpAIBAAKCAQEA" + strings.Repeat("q", 60), strings.Repeat("zzzz", 16) + "wxyz"}

func pem(label, headers string, body []string) string {
	return "-----BEGIN " + label + "-----\n" + headers + strings.Join(body, "\n") + "\n-----END " + label + "-----"
}

func TestRedactRemovesWholePrivateKeyBlocks(t *testing.T) {
	pgpBody := append(append([]string{}, keyBody...), "=abcd")
	blocks := []struct{ name, block string }{
		{"rsa", pem("RSA PRIVATE KEY", "", keyBody)},
		{"pkcs8", pem("PRIVATE KEY", "", keyBody)},
		{"ec", pem("EC PRIVATE KEY", "", keyBody)},
		{"openssh", pem("OPENSSH PRIVATE KEY", "", keyBody)},
		{"encrypted pkcs8", pem("ENCRYPTED PRIVATE KEY", "", keyBody)},
		{"encrypted rsa", pem("RSA PRIVATE KEY",
			"Proc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,"+strings.Repeat("0123456789ABCDEF", 2)+"\n\n", keyBody)},
		{"pgp", pem("PGP PRIVATE KEY BLOCK", "Version: GnuPG v2\n\n", pgpBody)},
		{"space-joined", "-----BEGIN RSA PRIVATE KEY----- " + strings.Join(keyBody, " ") + " -----END RSA PRIVATE KEY-----"},
	}
	for _, c := range blocks {
		t.Run(c.name, func(t *testing.T) {
			got := Redact("why does this key fail: " + c.block + " thanks")
			if want := "why does this key fail: [REDACTED] thanks"; got != want {
				t.Errorf("Redact = %q, want %q", got, want)
			}
		})
	}

	// The keyword alternative of secret starts earlier than the BEGIN line and
	// would otherwise eat only "-----BEGIN". Where the keyword itself is not
	// matched (JWT_SECRET=, client_secret:) the redaction of the block leaves
	// "[REDACTED]" as the value, which secret then takes with the keyword.
	for _, c := range []struct{ prefix, want string }{
		{"JWT_SECRET=", "set JWT_[REDACTED] done"},
		{"password=", "set [REDACTED] done"},
		{"password: ", "set [REDACTED] done"},
		{"token: ", "set [REDACTED] done"},
		{`client_secret: "`, "set client_[REDACTED] done"},
	} {
		t.Run("after "+c.prefix, func(t *testing.T) {
			got := Redact("set " + c.prefix + pem("RSA PRIVATE KEY", "", keyBody) + " done")
			if got != c.want {
				t.Errorf("Redact = %q, want %q", got, c.want)
			}
		})
	}

	// A service-account file pasted whole: newlines are a literal backslash-n.
	// The key name goes too: after the block pass, "private_key": "[REDACTED]\n"
	// is a keyword and a quoted value, and both go up to the closing quote.
	head := `{"private_key": "-----BEGIN PRIVATE KEY-----\n` + keyBody[0] + `\n` + keyBody[1]
	t.Run("json escaped, terminated", func(t *testing.T) {
		got := Redact(head + `\n-----END PRIVATE KEY-----\n", "client_email": "a@b.c"}`)
		if want := `{"[REDACTED], "client_email": "a@b.c"}`; got != want {
			t.Errorf("Redact = %q, want %q", got, want)
		}
	})
	t.Run("json escaped, unterminated", func(t *testing.T) {
		if got, want := Redact(head), `{"[REDACTED]`; got != want {
			t.Errorf("Redact = %q, want %q", got, want)
		}
	})

	// A truncated paste has no END line: the base64 after BEGIN still goes,
	// ordinary text after it stays.
	b1, b2 := strings.Repeat("A", 76), strings.Repeat("B", 75)+"="
	unterminated := "-----BEGIN RSA PRIVATE KEY-----\n" + b1 + "\n" + b2
	t.Run("unterminated, then prose", func(t *testing.T) {
		note := "Note: I cut it off here, what is wrong?"
		if got, want := Redact(unterminated+"\n"+note), "[REDACTED]\n"+note; got != want {
			t.Errorf("Redact = %q, want %q", got, want)
		}
	})

	// A BEGIN line inside a replaced block is not looked at again.
	t.Run("truncated block, then a full one", func(t *testing.T) {
		begin, end := "-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----"
		a := strings.Repeat("A", 64)
		got := Redact(begin + "\n" + a + "\n" + begin + "\n" + a + "\n" + end + " after")
		if want := "[REDACTED] after"; got != want {
			t.Errorf("Redact = %q, want %q", got, want)
		}
	})

	// The END line must start within 16384 characters of the BEGIN line's end,
	// counted in characters, not bytes. Past that the block is unterminated
	// and only the base64 after BEGIN goes.
	t.Run("END line at the scan limit", func(t *testing.T) {
		begin, end := "-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----"
		for _, c := range []struct {
			name, filler string
		}{{"ascii", "."}, {"multibyte", "\u00e9"}} {
			within := begin + strings.Repeat(c.filler, keyScanRunes) + end + " after"
			if got, want := Redact(within), "[REDACTED] after"; got != want {
				t.Errorf("%s, END starting at the limit: Redact = %q, want %q", c.name, got, want)
			}
			beyond := begin + strings.Repeat(c.filler, keyScanRunes+1) + end + " after"
			if got, want := Redact(beyond), "[REDACTED]"+strings.Repeat(c.filler, keyScanRunes+1)+end+" after"; got != want {
				t.Errorf("%s, END one past the limit: got %d bytes, want the text after the BEGIN line kept", c.name, len(got))
			}
		}
	})
}

// The scan limit is written as a literal on purpose: the test above derives
// its input from keyScanRunes, so it cannot notice the constant drifting from
// the plugin's 16384.
func TestRedactPrivateKeyScanWindowIsSixteenKiB(t *testing.T) {
	begin, end := "-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----"
	within := begin + strings.Repeat(".", 16384) + end + " after"
	if got, want := Redact(within), "[REDACTED] after"; got != want {
		t.Errorf("END starting 16384 characters after BEGIN: got %d bytes, want the whole block redacted", len(got))
	}
	beyond := begin + strings.Repeat(".", 16385) + end + " after"
	if got := Redact(beyond); !strings.Contains(got, end) {
		t.Errorf("END starting 16385 characters after BEGIN: block was redacted whole, want the scan to stop at 16384")
	}
}

func TestRedactKeepsPublicKeysAndCertificates(t *testing.T) {
	for _, label := range []string{"PUBLIC KEY", "CERTIFICATE"} {
		t.Run(label, func(t *testing.T) {
			in := "is this ok: " + pem(label, "", keyBody) + " thanks"
			if got := Redact(in); got != in {
				t.Errorf("Redact(%q) = %q, want it unchanged", in, got)
			}
		})
	}
}

// Python's \s and \w match every Unicode space and letter; Go's match ASCII
// only. These pin that the Go patterns still redact what the plugin redacts.
func TestRedactMatchesPythonUnicodeClasses(t *testing.T) {
	begin := "-----BEGIN RSA PRIVATE KEY-----"
	for _, c := range []struct{ name, in, want string }{
		{"em space after a colon", "password:\u2003hunter2hunter2", "[REDACTED]"},
		{"no-break space after a colon", "password:\u00a0hunter2hunter2", "[REDACTED]"},
		{"no-break space after Bearer", "Bearer\u00a0abcdefghijklmnop", "[REDACTED]"},
		{"letter outside ASCII in a bearer token", "Bearer abcd\u00e9fghij", "[REDACTED]"},
		{"em space after BEGIN", begin + "\u2003" + strings.Repeat("A", 64) + " tail", "[REDACTED] tail"},
		{"em space in a URL password", "postgres://app:pa\u2003ss@h/", "postgres://app:pa\u2003ss@h/"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// Accepted difference (a) from the comment in redact.go: \b is ASCII in Go, so
// where a non-ASCII letter sits right before sk- or a URL scheme Go redacts
// and the plugin, whose \b is Unicode, leaves the text alone. Redacting more
// is the safe direction.
func TestRedactASCIIWordBoundaryRedactsMore(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"sk- key after a letter", "x\u00e9sk-ant-" + strings.Repeat("a", 20), "x\u00e9[REDACTED]"},
		{"URL after a letter", "\u00e9postgres://app:S3cretPassw0rd@db/x", "\u00e9postgres://app:[REDACTED]@db/x"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestRedactRemovesWholeQuotedValue(t *testing.T) {
	for _, in := range []string{
		`{"password": "correct horse ` + `battery staple"}`,
		`{'password': 'correct horse ` + `battery staple'}`,
		`password = "correct horse ` + `battery staple" next`,
	} {
		got := Redact(in)
		if strings.Contains(got, "horse") || strings.Contains(got, "battery staple") {
			t.Errorf("Redact(%q) = %q, still holds part of the quoted password", in, got)
		}
	}
}

// HTTP Basic credentials are base64 of user:password, so they decode to a
// plaintext password. Redact handles "Bearer <token>" but must not let the
// Basic scheme through either: users paste curl commands into prompts, and
// capture stores those prompts.
func TestRedactRemovesHTTPBasicCredentials(t *testing.T) {
	const cred = "ZGVwbG95OnMzY3JldFBhc3N3b3Jk" // deploy:s3cretPassword
	for _, in := range []string{
		"Authorization: Basic " + cred,
		`curl -H "Authorization: Basic ` + cred + `" https://example.test/api`,
		`{"Authorization": "Basic ` + cred + `"}`,
	} {
		if out := Redact(in); strings.Contains(out, cred) {
			t.Errorf("Redact(%q) = %q, still holds the Basic credential", in, out)
		}
	}
}

// The header name and the scheme stay readable: only the credential goes.
func TestRedactKeepsBasicAuthHeaderNameAndScheme(t *testing.T) {
	const cred = "ZGVwbG95" + "OnMzY3JldFBhc3N3b3Jk"
	for _, c := range []struct{ in, want string }{
		{"Authorization: Basic " + cred, "Authorization: Basic [REDACTED]"},
		{`curl -H "Authorization: Basic ` + cred + `" https://example.test/api`, `curl -H "Authorization: Basic [REDACTED]" https://example.test/api`},
		{`{"Authorization": "Basic ` + cred + `"}`, `{"Authorization": "Basic [REDACTED]"}`},
	} {
		t.Run(c.in, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// Each header name, scheme spelling and credential shape, in each way a
// program writes a header, 600 lines in all. N is the header name, S the
// scheme and C the credential.
func TestRedactRemovesBasicCredentialInEveryHeaderForm(t *testing.T) {
	forms := []string{
		`N: S C`,
		`N=S C`,
		`N: "S C"`,
		`{"N": "S C"}`,
		`{\"N\": \"S C\"}`,
		`conn.setRequestProperty("N", "S C")`,
		`proxy_set_header N "S C";`,
		`{'N' => 'S C'}`,
		`headers['N'] = 'S C'`,
		"curl -H 'N: S\tC' https://example.test/api",
	}
	names := []string{"Authorization", "Proxy-Authorization", "HTTP_AUTHORIZATION", "authorization", "AUTHORIZATION"}
	schemes := []string{"Basic", "basic", "BASIC"}
	creds := []string{
		"ZGVwbG95OnMzY3JldFBhc3N3b3Jk",
		"YWRtaW46UzNjcmV0" + "UGFzc3cwcmQ=", // padding
		"deploy:" + "s3cretPassword",        // plaintext
		"YnhveTpR" + "VkhzSXZvZUxz",         // letters only, marked by mixed case
	}
	n := 0
	for _, form := range forms {
		for _, name := range names {
			for _, scheme := range schemes {
				for _, cred := range creds {
					in := strings.NewReplacer("N", name, "S", scheme, "C", cred).Replace(form)
					n++
					out := Redact(in)
					if strings.Contains(out, cred) {
						t.Errorf("Redact(%q) = %q, still holds the credential", in, out)
					}
					if !strings.Contains(out, name) {
						t.Errorf("Redact(%q) = %q, lost the header name", in, out)
					}
				}
			}
		}
	}
	if n != 600 {
		t.Errorf("checked %d lines, want 600", n)
	}
}

// A Basic match that is kept or rejected must not hide a real header after it.
func TestRedactRejectedBasicMatchDoesNotHideALaterHeader(t *testing.T) {
	const cred = "ZGVwbG95" + "OnMzY3JldFBhc3N3b3Jk"
	for _, c := range []struct{ name, in, want string }{
		{
			"a kept 512-character credential ends right before the next header",
			"Authorization: Basic " + strings.Repeat("1", 511) + "_Authorization: Basic " + cred,
			"Authorization: Basic [REDACTED]Authorization: Basic [REDACTED]",
		},
		{
			"a rejected match does not hide the next header",
			"Authorization: Basic " + strings.Repeat("X", 500) + "_authorization:basic " + cred,
			"Authorization: Basic " + strings.Repeat("X", 500) + "_authorization:basic [REDACTED]",
		},
		{
			"a placeholder that is not a credential does not hide the next one",
			"Authorization: Basic YOUR_CREDENTIALS_HERE then Authorization: Basic " + cred,
			"Authorization: Basic YOUR_CREDENTIALS_HERE then Authorization: Basic [REDACTED]",
		},
		{
			"a Basic match does not hide a keyword assignment after it",
			"Authorization: Basic YWRtaW46UzNjcmV0" + "UGFzc3cwcmQ= password=hunter2hunter2",
			"Authorization: Basic [REDACTED] [REDACTED]",
		},
		{
			"a non-ASCII letter before the name is not a letter Python's [a-z] counts",
			"\u00e9authorization: basic " + cred,
			"\u00e9authorization: basic [REDACTED]",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// The task's own failing case: the value after an upper-case name with a
// suffix must not survive.
func TestRedactRemovesSuffixedNameValues(t *testing.T) {
	for _, in := range []string{"DB_PASSWORD_PROD=" + "hunter2hunter2", "SECRET_KEY_BASE=" + "a1b2c3a1b2c3a1b2c3"} {
		if got := Redact(in); got == in {
			t.Errorf("Redact(%q) = %q, want the value redacted", in, got)
		}
	}
}

func TestRedactSuffixedNamesExactOutput(t *testing.T) {
	const v = "abcdef" + "123456"
	cases := []struct{ in, want string }{
		{"DB_PASSWORD_PROD=" + "hunter2hunter2", "DB_[REDACTED]"},
		{"SECRET_KEY_BASE=" + "a1b2c3a1b2c3a1b2c3", "[REDACTED]"},
		{"export GITHUB_TOKEN_RO=" + "ghxabc123abc123abc123", "export GITHUB_[REDACTED]"},
		{"DB_PASSWORD_PROD=" + "12345678", "DB_[REDACTED]"},
		{"GITHUB_TOKEN_READ_ONLY_FOR_CI=" + v, "GITHUB_[REDACTED]"},
		{"STRIPE_API_KEY_LIVE_EU_WEST_1=" + v, "STRIPE_[REDACTED]"},
		{"DB_PASSWORD2_PROD=" + v, "DB_[REDACTED]"},
		{"JWT_SECRET_SIGNING_KEY_X=" + v, "JWT_[REDACTED]"},
		{"DB_PASSWORD_PROD: " + `"longpassword"`, "DB_[REDACTED]"},
		{`{"DB_PASSWORD_PROD":"` + `longpassword"}`, `{"DB_[REDACTED]}`},
		{`{\"DB_PASSWORD_PROD\":\"` + `longpassword\"}`, `{\"DB_[REDACTED]}`},
		{"DB_PASSWORD_PROD => " + "'Tr0ub4dor-and-3'", "DB_[REDACTED]"},
		{"API_TOKEN_V2=" + v + " password=" + "hunter22x", "[REDACTED] [REDACTED]"},
	}
	// A bare keyword with a one-part suffix is redacted whole: no keyword
	// prefix is left behind.
	for _, name := range []string{
		"API_KEY_X", "APIKEY_X", "API_TOKEN_X", "ACCESS_TOKEN_X", "AUTH_TOKEN_X", "TOKEN_X",
		"SECRET_X", "PRIVATE_KEY_X", "ACCESS_KEY_X", "ACCOUNT_KEY_X", "PASSWORD_X", "PASSWD_X",
		"PWD_X", "PASSWORD2", "TOKEN_A_B_C_D_E_F",
	} {
		cases = append(cases, struct{ in, want string }{name + "=" + "valueabc123", "[REDACTED]"})
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// A suffixed match must not swallow the assignment after it.
func TestRedactSuffixedNameDoesNotHideTheAssignmentAfterIt(t *testing.T) {
	in := "TOKEN_COUNT=123456 API_TOKEN_X=" + "abcdef123456"
	if got, want := Redact(in), "TOKEN_COUNT=123456 [REDACTED]"; got != want {
		t.Errorf("Redact(%q) = %q, want %q", in, got, want)
	}
}

// A TOKEN name keeps a value of 1-64 digits. Where the value starts right
// after a backslash or '>', the plugin's regexp backtracks and takes that
// character into the value, so the digits are redacted.
func TestRedactSuffixedTokenDigitRule(t *testing.T) {
	cases := []struct{ in, want string }{
		{"TOKEN_COUNT=" + strings.Repeat("1", 65), "[REDACTED]"},
		{`TOKEN_COUNT="123456"`, "[REDACTED]"},
		{"SECRET_TOKEN_COUNT=123456", "[REDACTED]"},
		{`TOKEN_X=\123456`, "[REDACTED]"},
		{"TOKEN_COUNT=>123456", "[REDACTED]"},
		{"TOKEN_COUNT:>123456", "[REDACTED]"},
		{"API_TOKEN_X=>123456789", "[REDACTED]"},
		{"TOKEN_COUNT=123456 API_TOKEN_X=" + "abcdef123456", "TOKEN_COUNT=123456 [REDACTED]"},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestRedactKeepsSuffixedCountsAndLimits(t *testing.T) {
	for _, in := range []string{
		"TOKEN_COUNT=123456",
		"TOKEN2_COUNT=123456",
		"MAX_TOKEN_LIMIT=4096000",
		"TOKEN_COUNT=" + strings.Repeat("9", 64),
		"TOKEN_COUNT => 123456",
		"TOKEN_COUNT=> 123456",
		"token_count: 123456",
		"SECRET_ROTATION_DAYS=90",
		"PASSWORD_MIN_LENGTH=12",
		"TOKEN_A_B_C_D_E_F_G=" + "valueabc123",
		"db_password_prod=" + "hunter2",
		// Every rejected match restarts one character later: a retry that
		// does not advance hangs here.
		strings.Repeat("TOKEN_COUNT=123456 ", 50),
	} {
		if got := Redact(in); got != in {
			t.Errorf("Redact(%q) = %q, want it unchanged", in, got)
		}
	}
}

// A quoted password value may hold spaces (a passphrase). Redact must remove
// the whole quoted value, not only its first word.
func TestRedactRemovesAWholeQuotedPassphrase(t *testing.T) {
	for _, in := range []string{
		`password: "correct horse battery staple"`,
		`DB_PASSWORD='correct horse battery staple'`,
		`{"password": "correct horse battery staple"}`,
	} {
		out := Redact(in)
		for _, word := range []string{"horse", "battery", "staple"} {
			if strings.Contains(out, word) {
				t.Errorf("Redact(%q) = %q, still holds %q from the passphrase", in, out, word)
			}
		}
	}
}

// Every keyword of the secret pattern takes a quoted passphrase whole, in each
// way a value is assigned. The passphrase holds spaces, a comma and a
// semicolon, none of which may end the value.
func TestRedactRemovesQuotedValuesForEveryKeyword(t *testing.T) {
	keywords := []string{
		"password", "passwd", "pwd", "secret", "token", "api_key", "api_token",
		"access_token", "auth_token", "private_key", "access_key", "account_key",
		"AWS_SECRET_ACCESS_KEY",
	}
	const value = "correct horse, battery; staple"
	forms := []struct{ name, tmpl string }{
		{"colon, double quotes", `K: "V"`},
		{"equals, single quotes", `K='V'`},
		{"json", `{"K": "V"}`},
		{"json escaped", `{\"K\": \"V\"}`},
		{"fat arrow", `K => "V"`},
	}
	for _, k := range keywords {
		for _, f := range forms {
			t.Run(k+" "+f.name, func(t *testing.T) {
				in := strings.NewReplacer("K", k, "V", value).Replace(f.tmpl)
				out := Redact(in)
				if !strings.Contains(out, placeholder) {
					t.Errorf("Redact(%q) = %q, want a %s", in, out, placeholder)
				}
				for _, word := range []string{"correct", "horse", "battery", "staple"} {
					if strings.Contains(out, word) {
						t.Errorf("Redact(%q) = %q, still holds %q", in, out, word)
					}
				}
			})
		}
	}
}

// Unquoted values, unclosed quotes and values under six characters are cut
// where they always were.
func TestRedactKeepsUnquotedAndShortQuotedValuesAsBefore(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"unquoted", `password: hunter2 and more`, `[REDACTED] and more`},
		{"unclosed quote", `password: "correct horse`, `[REDACTED] horse`},
		{"short quoted", `password: "my pw"`, `password: "my pw"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// A quoted value goes up to and including its closing quote, as in redact.py.
func TestRedactQuotedValueExactOutput(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"plain", `password: "correct horse battery staple"`, `[REDACTED]`},
		{"env style", `DB_PASSWORD='correct horse battery staple'`, `DB_[REDACTED]`},
		{"json", `{"password": "correct horse battery staple"}`, `{"[REDACTED]}`},
		{"json escaped", `{\"password\": \"correct horse battery staple\"}`, `{\"[REDACTED]}`},
		{"fat arrow", `api_key => "correct horse battery staple"`, `[REDACTED]`},
		{"text after the value", `token: 'correct horse battery staple', next`, `[REDACTED], next`},
		{"comma inside quotes", `{"password": "ab,cdefgh12345"}`, `{"[REDACTED]}`},
		{"semicolon inside quotes", `{"password": "p@ss;word12345"}`, `{"[REDACTED]}`},
		{"single word", `{"password": "Tr0ub4dor-and-3"}`, `{"[REDACTED]}`},
		{"python dict", `{'password': 'correct horse battery staple'}`, `{'[REDACTED]}`},
		{"text after a spaced assignment", `password = "correct horse battery staple" next`, `[REDACTED] next`},
		{"two json members", `{"api_key": "abcdef123456", "token": "zyxwvu987654"}`, `{"[REDACTED], "[REDACTED]}`},
		{"two assignments", `token: "abcdef123456" password="hunter22hunter"`, `[REDACTED] [REDACTED]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// Fake PuTTY key material only: the repo is public.
var (
	ppkPublic = "AAAAB3NzaC1yc2EAAAADAQAB"
	ppkLine   = "AAAAgQC" + strings.Repeat("q", 57)
	ppkLast   = "Zz9Yy8Xx"

	ppkPrefixes = []string{
		"", "  ", strings.Repeat(" ", 8), strings.Repeat(" ", 40), "\t", "> ", "# ", "// ", "- ",
		"* ", " * ", "| ", "    | ", ";; ", "-- ", "% ", "1: ",
	}
	// LF, CRLF, single-escaped (JSON in a prompt) and double-escaped (JSON in
	// JSON) \n and \r\n.
	ppkEOLs = []string{"\n", "\r\n", `\n`, `\r\n`, `\\n`, `\\r\\n`}
)

type ppkKey struct {
	version        string
	encrypted, mac bool
	eol, prefix    string
}

func (k ppkKey) String() string {
	encryption := "none"
	if k.encrypted {
		encryption = "aes256-cbc"
	}
	lines := []string{
		"PuTTY-User-Key-File-" + k.version + ": ssh-rsa",
		"Encryption: " + encryption,
		"Comment: k",
		"Public-Lines: 1",
		ppkPublic,
	}
	if k.encrypted {
		lines = append(lines, "Key-Derivation: Argon2id", "Argon2-Memory: 8192",
			"Argon2-Passes: 13", "Argon2-Parallelism: 1",
			"Argon2-Salt: "+strings.Repeat("ab", 16))
	}
	lines = append(lines, "Private-Lines: 3", ppkLine, ppkLine, ppkLast)
	if k.mac {
		n := 40
		if k.version == "3" {
			n = 64
		}
		lines = append(lines, "Private-MAC: "+strings.Repeat("0", n))
	}
	return k.prefix + strings.Join(lines, k.eol+k.prefix)
}

// wantPuttyRedacted fails unless the private lines and the MAC are gone, and
// got holds n public lines, n placeholders and n copies of tail.
func wantPuttyRedacted(t *testing.T, got string, n int, tail string) {
	t.Helper()
	for _, gone := range []string{ppkLine, ppkLast, "Private-MAC"} {
		if strings.Contains(got, gone) {
			t.Errorf("still holds %q: %q", gone, got)
		}
	}
	for _, kept := range []string{ppkPublic, placeholder, tail} {
		if c := strings.Count(got, kept); c != n {
			t.Errorf("holds %q %d times, want %d: %q", kept, c, n, got)
		}
	}
}

func TestRedactRemovesPuttyPrivateLines(t *testing.T) {
	public := "PuTTY-User-Key-File-3: ssh-rsa\nPublic-Lines: 1\nAAAAB3NzaC1yc2E\n"
	for _, c := range []struct{ name, in, want string }{
		{
			"key with MAC", public + "Private-Lines: 2\nAAAAgQDabcdefghijkl\nAAAAgQDmnopqrstuvwx\nPrivate-MAC: 0123abcd\nthanks",
			public + "[REDACTED]\nthanks",
		},
		{"v1 hash", "Private-Lines: 1\nZz9Yy8Xx\nPrivate-Hash: 0123abcd", "[REDACTED]"},
		{"no MAC, CRLF", "Private-Lines: 2\r\nAAA\r\nBBB\r\nkeep", "[REDACTED]\r\nkeep"},
		{"cut off", "Private-Lines: 3\nAAA", "[REDACTED]"},
		{"zero lines", "Private-Lines: 0\nkeep", "[REDACTED]\nkeep"},
		{"escaped", `{"k":"Private-Lines: 1\nAAA\nPrivate-MAC: 0f"}`, `{"k":"[REDACTED]"}`},
		{"quoted reply", "> Private-Lines: 1\n> AAA\n> Private-MAC: 0f", "> [REDACTED]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestRedactRemovesEveryPuttyKeyVersion(t *testing.T) {
	for _, c := range []struct {
		name, tail string
		key        ppkKey
		sep        string
	}{
		{"v3", " thanks", ppkKey{version: "3", mac: true, eol: "\n"}, ""},
		{"v3 encrypted", " thanks", ppkKey{version: "3", encrypted: true, mac: true, eol: "\n"}, ""},
		{"v2", " thanks", ppkKey{version: "2", mac: true, eol: "\n"}, ""},
		{"v3 truncated", "what is wrong?", ppkKey{version: "3", eol: "\n"}, "\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Redact("help: " + c.key.String() + c.sep + c.tail)
			wantPuttyRedacted(t, got, 1, c.tail)
			if c.key.encrypted && !strings.Contains(got, "Argon2-Salt: ") {
				t.Errorf("lost the Argon2-Salt line: %q", got)
			}
		})
	}
}

// What a paste puts in front of each line (indent, quote, list or comment
// marker, line number) does not hide the body.
func TestRedactRemovesPuttyKeysUnderAnyLinePrefix(t *testing.T) {
	for _, eol := range ppkEOLs {
		for _, mac := range []bool{true, false} {
			var keys []string
			tail := "what is wrong?"
			if mac {
				tail = " thanks"
			}
			for _, p := range ppkPrefixes {
				after := tail
				if !mac {
					after = eol + p + tail
				}
				keys = append(keys, ppkKey{version: "3", mac: mac, eol: eol, prefix: p}.String()+after)
			}
			t.Run(fmt.Sprintf("eol %q mac %v", eol, mac), func(t *testing.T) {
				wantPuttyRedacted(t, Redact("help: "+strings.Join(keys, eol)), len(ppkPrefixes), tail)
			})
		}
	}
}

// Blank lines, empty or holding spaces, do not use up the header's line count.
func TestRedactRemovesDoubleSpacedPuttyKeys(t *testing.T) {
	for _, eol := range ppkEOLs {
		for _, gap := range []string{eol + eol, eol + "  " + eol} {
			t.Run(fmt.Sprintf("%q", gap), func(t *testing.T) {
				key := ppkKey{version: "3", mac: true, eol: gap}
				got := Redact("help: " + key.String() + gap + "what is wrong?")
				wantPuttyRedacted(t, got, 1, "what is wrong?")
			})
		}
	}
}

// The pass takes the header's N lines whatever they hold, so prose and a paste
// cut off mid-body lose more than the key, but no more than N lines.
func TestRedactPuttyLineCountOverreachIsBounded(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"prose", "set Private-Lines: 2 in the header\nnext line\nthird\nfourth line", "set [REDACTED]\nfourth line"},
		{"cut off", "help: Private-Lines: 3\n" + ppkLine + "\nwhat is wrong?\nmore\nkeep this", "help: [REDACTED]\nkeep this"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestRedactKeepsTextWithoutAPuttyLineCount(t *testing.T) {
	for _, in := range []string{"Private-Lines: 1234\nkeep", "Private-Lines: many\nkeep"} {
		if got := Redact(in); got != in {
			t.Errorf("Redact(%q) = %q, want it unchanged", in, got)
		}
	}
}

// jsonText is v as the JSON text a program would log. '<', '>' and '&' stay as
// they are, as in Python's json.dumps, so '=>' is still a separator.
func jsonText(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// basicCred is base64 of a fake user and password.
const basicCred = "YWRtaW46UzNjcmV0" + "UGFzc3cwcmQ="

// A logged line whose body is itself JSON escapes each quote and line break
// once more per level.
func TestRedactRemovesNestedJSONSecretsAtEveryDepth(t *testing.T) {
	body := "MIIEpAIBAAKCAQEA" + strings.Repeat("q", 60)
	ppk := strings.Join([]string{"Private-Lines: 2", ppkLine, ppkLast, "end"}, "\r\n")
	sk := skKeys[0]
	type object = map[string]string
	for _, c := range []struct {
		name string
		obj  object
		gone string
	}{
		{"password", object{"password": "hunter22" + "secret"}, "hunter22secret"},
		{"passphrase", object{"password": "correct horse " + "battery"}, "battery"},
		{"suffixed name", object{"DB_PASSWORD_PROD": "long" + "password"}, "longpassword"},
		{"basic header", object{"Authorization": "Basic " + basicCred}, basicCred},
		{"cut-off PEM", object{"key": "-----BEGIN RSA " + "PRIVATE KEY-----\n" + body}, body},
		{"PuTTY", object{"ppk": ppk}, ppkLast},
		// A tab shows as \t once the text is in a JSON string.
		{"tab-indented cut-off PEM", object{"key": "-----BEGIN RSA " + "PRIVATE KEY-----\n\t" + body}, body},
		{"PuTTY with a tab before the count", object{"ppk": strings.Replace(ppk, ": 2", ":\t2", 1)}, ppkLast},
		{"PuTTY with a tab on a blank line", object{"ppk": strings.Replace(ppk, ppkLine, ppkLine+"\r\n\t", 1)}, ppkLast},
		// The message has quotes of its own: one more level of escaping.
		{"quoted assignment", object{"m": `password="hunter22` + `secret"`}, "hunter22secret"},
		{"quoted passphrase", object{"m": `{"password": "correct horse ` + `battery"}`}, "battery"},
		{"quoted suffixed", object{"m": `DB_PASSWORD_PROD="long` + `password"`}, "longpassword"},
		{"quoted header", object{"m": `{"Authorization": "Basic ` + basicCred + `"}`}, basicCred},
		{"java header", object{"m": `setRequestProperty("Authorization", "Basic ` + basicCred + `")`}, basicCred},
		{"nginx header", object{"m": `proxy_set_header Authorization "Basic ` + basicCred + `"`}, basicCred},
		// The escape before the name ends in a letter: \n, \t.
		{"header after a line break", object{"m": "GET /\r\nAuthorization: Basic " + basicCred}, basicCred},
		{"sk key after a line break", object{"m": "keys:\n" + sk}, sk[len(sk)-12:]},
		{"sk key after a tab", object{"m": "keys:\t" + sk}, sk[len(sk)-12:]},
		// A line break and an indent between the separator and the value.
		{"value on the next line", object{"m": "password:\n  hunter22" + "secret"}, "hunter22secret"},
		{"suffixed value on the next line", object{"m": "DB_PASSWORD_PROD:\r\n    long" + "password"}, "longpassword"},
	} {
		text := jsonText(t, c.obj)
		for depth := range 5 {
			t.Run(fmt.Sprintf("%s depth %d", c.name, depth), func(t *testing.T) {
				wantRedacted(t, text, c.gone)
			})
			text = jsonText(t, object{"msg": text})
		}
	}
}

// Each row is redacted as plain text; the same row after a line break in a JSON
// string must be too, one level deep and three.
func TestRedactRemovesEverySecretTableRowInNestedJSON(t *testing.T) {
	type row = struct{ in, value string }
	var rows []row
	rows = append(rows, quotedKeySecrets...)
	rows = append(rows, fatArrowSecrets...)
	rows = append(rows, envAndURLSecrets...)
	rows = append(rows,
		row{"DB_PASSWORD_PROD => " + "'Tr0ub4dor-and-3'", "Tr0ub4dor-and-3"},
		row{"SECRET_KEY_BASE=" + "a1b2c3a1b2c3a1b2c3", "a1b2c3a1b2c3a1b2c3"},
		row{"export GITHUB_TOKEN_RO=" + "ghxabc123abc123abc123", "ghxabc123abc123abc123"},
		row{"DB_PASSWORD_PROD=" + "hunter2hunter2", "hunter2hunter2"},
		row{"DB_PASSWORD_PROD=" + "correcthorsebattery", "correcthorsebattery"},
		row{"DB_PASSWORD_PROD=" + "12345678", "12345678"},
		row{"GITHUB_TOKEN_READ_ONLY_FOR_CI=" + "abcdef123456", "abcdef123456"},
		row{"STRIPE_API_KEY_LIVE_EU_WEST_1=" + "abcdef123456", "abcdef123456"},
		row{"DB_PASSWORD2_PROD=" + "abcdef123456", "abcdef123456"},
		row{"JWT_SECRET_SIGNING_KEY_X=" + "abcdef123456", "abcdef123456"},
		row{`DB_PASSWORD_PROD: "` + `longpassword"`, "longpassword"},
		row{`{"DB_PASSWORD_PROD":"` + `longpassword"}`, "longpassword"},
		row{`{\"DB_PASSWORD_PROD\":\"` + `longpassword\"}`, "longpassword"},
	)
	for _, key := range append(append([]string{}, vendorKeys...), skKeys...) {
		rows = append(rows, row{key, key[len(key)-12:]})
	}
	for _, r := range rows {
		once := jsonText(t, map[string]string{"msg": "log\n" + r.in})
		three := jsonText(t, []string{jsonText(t, []string{once})})
		for level, text := range map[int]string{1: once, 3: three} {
			t.Run(fmt.Sprintf("level %d %s", level, r.in), func(t *testing.T) {
				wantRedacted(t, text, r.value)
			})
		}
	}
}

func TestRedactNestedJSONExactOutput(t *testing.T) {
	sk := skKeys[0]
	for _, c := range []struct{ name, in, want string }{
		{"keyword", `{\\\"password\\\": \\\"hunter22` + `secret\\\"}`, `{\\\"[REDACTED]}`},
		{"suffixed", `{\\\"DB_PASSWORD_PROD\\\": \\\"long` + `password\\\"}`, `{\\\"DB_[REDACTED]}`},
		{"header after \\n", `GET /\nAuthorization: Basic ` + basicCred, `GET /\nAuthorization: Basic [REDACTED]`},
		{"header after \\u", `a\u000aAuthorization: Basic ` + basicCred, `a\u000aAuthorization: Basic [REDACTED]`},
		{"header after %XX", "q=a%3Dauthorization: basic " + basicCred, "q=a%3Dauthorization: basic [REDACTED]"},
		// The escape itself stays.
		{"sk key after \\r", `a\r` + sk, `a\r[REDACTED]`},
		{"sk key after \\u", `a\u003c` + sk, `a\u003c[REDACTED]`},
		{"sk key after %XX", "q=a%3d" + sk, "q=a%3d[REDACTED]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// A TOKEN name keeps a value of digits alone when nested too. As in the plugin,
// digits right after an escaped line break are redacted: its regexp backtracks
// and takes the escape's letter into the value.
func TestRedactNestedSuffixedTokenDigitRule(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{\\\"TOKEN_COUNT\\\": 123456}`, `{\\\"TOKEN_COUNT\\\": 123456}`},
		{`TOKEN_COUNT\\\":\n123456`, "[REDACTED]"},
		{`TOKEN_COUNT\\\":\r123456`, "[REDACTED]"},
		{`TOKEN_COUNT\\\":\t123456`, "[REDACTED]"},
	} {
		t.Run(c.in, func(t *testing.T) {
			if got := Redact(c.in); got != c.want {
				t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// The nested separator is its own pattern: widened inside secret, an escaped
// name earlier on a line would swallow a later password= and leak its value.
func TestRedactEscapedNameDoesNotHideTheAssignmentAfterIt(t *testing.T) {
	wantRedacted(t, `\\\"token\\\": \\\"abc... password="hunter22`+`secret"`, "hunter22")
}

func TestRedactKeepsNestedJSONAndEscapedProse(t *testing.T) {
	for _, in := range []string{
		`{\\\"token\\\": null}`,
		`the \\\"password\\\" field is required`,
		`\nmulti-task-learning-pipeline-tuning`,
		`\nxauthorization: basic ` + basicCred,
	} {
		t.Run(in, func(t *testing.T) {
			if got := Redact(in); got != in {
				t.Errorf("Redact(%q) = %q, want it unchanged", in, got)
			}
		})
	}
}

// userPassword is the password in the -u and --user tables.
const userPassword = "S3cret" + "Passw0rd"

// wantExact fails unless in comes back as want.
func wantExact(t *testing.T, in, want string) {
	t.Helper()
	if got := Redact(in); got != want {
		t.Errorf("Redact(%q) = %q, want %q", in, got, want)
	}
}

// wantOnePlaceholder fails unless in comes back with exactly one placeholder and
// without gone.
func wantOnePlaceholder(t *testing.T, in, gone string) {
	t.Helper()
	got := Redact(in)
	if strings.Count(got, placeholder) != 1 || strings.Contains(got, gone) {
		t.Errorf("Redact(%q) = %q, want one %s and no %q", in, got, placeholder, gone)
	}
}

// Only the password of -u, -U, --user and --proxy-user goes, so the flag, the
// user name and the rest of the command stay readable.
func TestRedactRemovesUserFlagPasswords(t *testing.T) {
	const pw = userPassword
	type row struct{ in, want string }
	var rows []row
	for _, c := range []struct{ before, after string }{
		{"-u admin:", ""},
		{"--user admin:", ""},
		{"--user=admin:", ""},
		{"-uadmin:", ""},
		{"-u$USER:", ""},
		{"-u${USER}:", ""},
		{"-u:", ""},
		{"-u :", ""},
		{"-sSu admin:", ""},
		{"-U proxy:", ""},
		{"--proxy-user proxy:", ""},
		{`-u "$USER":`, ""},
		{`-u "admin":`, ""},
		{"-u 'admin':", ""},
		{"-u $USER:", ""},
		{`-u "admin:`, `"`},
		{"--user='admin:", "'"},
	} {
		rows = append(rows, row{
			"curl " + c.before + pw + c.after + " https://x.test",
			"curl " + c.before + placeholder + c.after + " https://x.test",
		})
	}
	rows = append(rows,
		// Quoted and other values.
		row{`curl -u "admin:my pass ` + pw + `" x`, `curl -u "admin:[REDACTED]" x`},
		row{`curl -u admin:"my ` + pw + `" x`, `curl -u admin:[REDACTED] x`},
		row{`curl -u 'admin':'` + pw + `' x`, `curl -u 'admin':[REDACTED] x`},
		row{`curl -u "$USER:` + pw + `" x`, `curl -u "$USER:[REDACTED]" x`},
		row{`curl -u 'admin:$ecret` + pw + `' x`, `curl -u 'admin:[REDACTED]' x`},
		row{`curl -u admin:a:b@c,d;` + pw + ` x`, `curl -u admin:[REDACTED] x`},
		row{`curl -u admin:p x`, `curl -u admin:[REDACTED] x`},
		row{`curl -u"admin:` + pw + `" x`, `curl -u"admin:[REDACTED]" x`},
		row{`$CURL -u admin:` + pw + ` x.test`, `$CURL -u admin:[REDACTED] x.test`},
		// Not a uid:gid pair: the user name is abu=1.
		row{`curl -uabu=1:2 x`, `curl -uabu=1:[REDACTED] x`},
		// Lists, JSON and escapes.
		row{`["curl","-u","admin:` + pw + `","x"]`, `["curl","-u","admin:[REDACTED]","x"]`},
		row{`{"cmd": "curl -u admin:\"my ` + pw + `\" x"}`, `{"cmd": "curl -u admin:[REDACTED] x"}`},
		row{`a\ncurl -u admin:` + pw + ` x`, `a\ncurl -u admin:[REDACTED] x`},
		// Any command's -u counts, as in the plugin, so the text after the first
		// ':' goes from these harmless values too.
		row{`docker exec -u node:node app`, `docker exec -u node:[REDACTED] app`},
		row{`rsync -avu host:/srv/app .`, `rsync -avu host:[REDACTED] .`},
		row{`date -u +%H:%M`, `date -u +%H:[REDACTED]`},
	)
	for _, r := range rows {
		t.Run(r.in, func(t *testing.T) { wantExact(t, r.in, r.want) })
	}

	// Glued quotes and JSON-escaped text, where the backslashes are literal.
	for _, in := range []string{
		`curl -u \"admin\":\"` + pw + `\" x`,
		`curl -u'$USER:` + pw + `' x`,
		`-u \"admin:` + pw + ` z\"`,
		`{"cmd": "curl -u \"$USER\":` + pw + ` x"}`,
		`curl -u admin:"my\"x ` + pw + `" x`,
	} {
		t.Run(in, func(t *testing.T) { wantRedacted(t, in, pw) })
	}
}

// Every flag with every user name and quoting, plain and JSON-encoded, then -u,
// -U, --user and --proxy-user in an argument list.
func TestRedactRemovesEveryCoveredUserFlagShape(t *testing.T) {
	const pw = userPassword
	var lines []string
	for _, flag := range []string{"-u ", "-u", "-U ", "-sSu ", "--user ", "--user=", "--proxy-user "} {
		for _, user := range []string{"admin", "a.b+c@corp.test", "$USER", "${USER}", `CORP\admin`, ""} {
			values := []string{user + ":" + pw}
			for _, q := range []string{"'", `"`} {
				values = append(values,
					q+user+q+":"+pw,
					user+":"+q+"my "+pw+q,
					q+user+q+":"+q+"my "+pw+q,
					q+user+":my "+pw+q)
			}
			for _, value := range values {
				// Not covered: an empty quoted user name glued to the flag.
				if flag == "-u" && user == "" && (value[0] == '\'' || value[0] == '"') {
					continue
				}
				command := "curl " + flag + value + " x"
				lines = append(lines, command, jsonText(t, map[string]string{"cmd": command}))
			}
		}
	}
	for _, q := range []string{"'", `"`} {
		for _, flag := range []string{"-u", "-U", "--user", "--proxy-user"} {
			argv := "[" + q + "curl" + q + ", " + q + flag + q + ", " + q + "admin:my " + pw + q + "]"
			lines = append(lines, argv, jsonText(t, argv))
		}
	}
	for _, line := range lines {
		wantOnePlaceholder(t, line, pw)
	}
	if len(lines) != 760 {
		t.Errorf("checked %d lines, want 760", len(lines))
	}
}

// Each further JSON level adds backslashes before the argument's own quotes: 31
// of them at the fourth.
func TestRedactRemovesUserFlagPasswordsInNestedJSON(t *testing.T) {
	const pw = userPassword
	for _, line := range []string{
		`curl -u "admin:` + pw + `" x`,
		`curl -u "admin":"` + pw + `" x`,
		`curl -u"admin:` + pw + `" x`,
		`curl --user="admin:my pass ` + pw + `" x`,
		`curl -u admin:"my ` + pw + `" x`,
		`["curl", "-u", "admin:` + pw + `"]`,
		"[\n  \"curl\",\n  \"-u\",\n  \"admin:" + pw + "\"\n]",
	} {
		text := jsonText(t, map[string]string{"m": line})
		for depth := range 5 {
			t.Run(fmt.Sprintf("%s depth %d", line, depth), func(t *testing.T) {
				wantOnePlaceholder(t, text, pw)
			})
			text = jsonText(t, map[string]string{"msg": text})
		}
	}
}

func TestRedactRemovesAUserFlagPasswordOfAnyLength(t *testing.T) {
	wantExact(t, "curl -u admin:"+strings.Repeat("a", 5000)+"tail x", "curl -u admin:[REDACTED] x")
}

// A flag that is kept or redacted must not hide a password after it.
func TestRedactUserFlagReferenceDoesNotHideALaterPassword(t *testing.T) {
	const pw = userPassword
	for _, c := range []struct{ in, want string }{
		{"curl -u $U:$P x; curl -u admin:" + pw + " y", "curl -u $U:$P x; curl -u admin:[REDACTED] y"},
		{"docker run -u 1000:1000 img; curl -u admin:" + pw + " y", "docker run -u 1000:1000 img; curl -u admin:[REDACTED] y"},
		{"curl -u admin:" + pw + " -U proxy:" + pw + " x", "curl -u admin:[REDACTED] -U proxy:[REDACTED] x"},
		{"curl -u admin:" + pw + " password=" + "hunter22x", "curl -u admin:[REDACTED] [REDACTED]"},
	} {
		t.Run(c.in, func(t *testing.T) { wantExact(t, c.in, c.want) })
	}
}

// No password: a bare or empty user, a uid:gid pair, a URL, a variable or
// placeholder, and text that only names the flag.
func TestRedactKeepsUserFlagTextWithoutAPassword(t *testing.T) {
	for _, in := range []string{
		"curl -u admin https://ci.example.test:8443/api",
		"curl -u admin: https://x.test",
		"curl -u: x",
		"sudo -u postgres psql",
		"git push -u origin HEAD:main",
		"systemctl --user status: ok",
		"curl -u '' https://x.test:8443/a",
		`curl -u "admin":"" https://x.test`,
		"docker run -u 1000:1000 img",
		"docker run -u1000:1000 img",
		`docker run --user "1000:1000" img`,
		`docker run --user "$(id -u):$(id -g)" img`,
		`docker run -u "$(id -u)":"$(id -g)" img`,
		"docker run -u $(id -u):$(id -g) img",
		"docker run -u$(id -u):$(id -g) img",
		"curl -u $USER:$PASS https://x.test",
		"curl -u$USER:$PASS x",
		`curl -u "${USER}:${PASS}" https://x.test`,
		`curl -u "$USER":"$PASS" https://x.test`,
		`curl -u "$USER:$PASS" https://x.test`,
		"curl -u <user>:<password> https://x.test",
		`sqlmap -u "http://site.test/?id=1"`,
		"ffuf -u https://site.test:8443/FUZZ",
		"pip install --user git+https://github.com/x/y",
		`the "-u" option: it sets the user`,
		"'-u' means: unbuffered output",
		"-u: the user name",
		"use -u/--user: name and password",
		`{"--user": "admin", "x": "y"}`,
		`["curl","-u","admin","https://x.test:8443"]`,
		`p.add_argument("--user")  # note: required`,
		`p.add_argument("-u", "--user", help="login: name")`,
		"curl -u {user}:{password} x",
		"run curl -u to authenticate",
		`curl --user-agent "probe:1.0 beta" x`,
		"x-u admin:" + "hunter22",
	} {
		t.Run(in, func(t *testing.T) { wantExact(t, in, in) })
	}
}

func TestRedactKeepsUserFlagReferencesInNestedJSON(t *testing.T) {
	for _, line := range []string{
		`curl -u "$USER:$PASS" x`,
		`curl -u "$USER":"$PASS" x`,
		`docker run --user "1000:1000" img`,
		`curl -u "admin" https://x.test:8443`,
	} {
		text := jsonText(t, map[string]string{"m": line})
		for depth := range 5 {
			t.Run(fmt.Sprintf("%s depth %d", line, depth), func(t *testing.T) { wantExact(t, text, text) })
			text = jsonText(t, map[string]string{"msg": text})
		}
	}
}

// hexToken has the shape of a Django REST Framework or classic GitHub token.
const hexToken = "9944b09199c6" + "2bcf9418ad84" + "6dd0e4bbdfc6ee4b"

// Each header name and scheme spelling in each way a program writes a header, 90
// lines in all. N is the header name, S the scheme and C the credential. Only
// the value goes, so the rest of each line comes back unchanged.
func TestRedactRemovesAuthorizationTokenInEveryHeaderForm(t *testing.T) {
	forms := []string{
		`N: S C`,
		`N=S C`,
		`N: "S C"`,
		`{"N": "S C"}`,
		`{\"N\": \"S C\"}`,
		`conn.setRequestProperty("N", "S C")`,
		`proxy_set_header N "S C";`,
		`{'N' => 'S C'}`,
		`headers['N'] = 'S C'`,
		"curl -H 'N: S\tC' https://example.test/api",
	}
	n := 0
	for _, form := range forms {
		for _, name := range []string{"Authorization", "HTTP_AUTHORIZATION", "authorization"} {
			for _, scheme := range []string{"Token", "token", "TOKEN"} {
				in := strings.NewReplacer("N", name, "S", scheme, "C", hexToken).Replace(form)
				n++
				wantExact(t, in, strings.Replace(in, hexToken, placeholder, 1))
			}
		}
	}
	if n != 90 {
		t.Errorf("checked %d lines, want 90", n)
	}
}

// Shapes other than hex: mixed case with no digit, user:password, base64
// padding, the shortest value that goes and one longer than the 512 characters
// Basic's pattern stops at.
func TestRedactRemovesEveryAuthorizationTokenShape(t *testing.T) {
	for _, value := range []string{
		"YnhveTpR" + "VkhzSXZvZUxz",
		"admin:" + "hunterhunter",
		"abcdefghijklmnop" + "==",
		"abc" + "123",
		strings.Repeat("A1b2C3", 100) + "tail9",
	} {
		t.Run(value[:6], func(t *testing.T) {
			wantExact(t, "Authorization: Token "+value, "Authorization: Token [REDACTED]")
		})
	}
}

func TestRedactRemovesAuthorizationTokenInNestedJSON(t *testing.T) {
	type object = map[string]string
	for _, c := range []struct {
		name string
		obj  object
	}{
		{"header map", object{"Authorization": "Token " + hexToken}},
		{"quoted header map", object{"m": `{"Authorization": "Token ` + hexToken + `"}`}},
		{"header after a line break", object{"m": "GET /\r\nAuthorization: Token " + hexToken}},
	} {
		text := jsonText(t, c.obj)
		for depth := range 5 {
			t.Run(fmt.Sprintf("%s depth %d", c.name, depth), func(t *testing.T) {
				wantOnePlaceholder(t, text, hexToken)
			})
			text = jsonText(t, object{"msg": text})
		}
	}
}

// A keyword assignment after the scheme or as its value, and a header after a
// placeholder, still go.
func TestRedactAuthorizationTokenDoesNotHideTheSecretAfterIt(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{
			"Authorization: Token " + hexToken + " password=" + "hunter2hunter2",
			"Authorization: Token [REDACTED] [REDACTED]",
		},
		{"Authorization: Token token=" + "ab:cdefghijkl", "Authorization: Token [REDACTED]"},
		{
			"Authorization: Token YOUR_TOKEN_HERE then Authorization: Token " + hexToken,
			"Authorization: Token YOUR_TOKEN_HERE then Authorization: Token [REDACTED]",
		},
	} {
		t.Run(c.in, func(t *testing.T) { wantExact(t, c.in, c.want) })
	}
}

// "token" starts ordinary sentences, and placeholders and short values are no
// credential.
func TestRedactKeepsAuthorizationTokenProse(t *testing.T) {
	for _, in := range []string{
		"Authorization: Token expired: sign in again",
		"Authorization: token expired: sign in again",
		"Authorization: token missing/invalid",
		"Authorization: Token authentication is used",
		"Authorization: Token YOUR_TOKEN_HERE",
		"Authorization: Token <token>",
		"Authorization: Token $TOKEN_VALUE",
		"Authorization: Token {token}",
		"Authorization: Token abc12",
		"Authorization: Token\n" + hexToken,
		"xauthorization: token " + hexToken,
		`req.Header.Set("Authorization", "Token "+tok)`,
	} {
		t.Run(in, func(t *testing.T) { wantExact(t, in, in) })
	}
}

// Fake values, built by concatenation so the source holds no complete literal.
var (
	goDeclValue = "Tr0ub4dor-" + "and-3-horses"
	goDeclBasic = "dXNlcjpw" + "YXNzd29yZDEyMw=="
	goDeclToken = "9944b09199c6" + "2bcf9418ad84"
)

// A Go short variable declaration separates the name from the value with ':='.
func TestRedactRemovesGoDeclarationValues(t *testing.T) {
	for _, c := range []struct{ name, in, value string }{
		{"password", `password := "` + goDeclValue + `"`, goDeclValue},
		{"token", `token := "` + goDeclValue + `"`, goDeclValue},
		{"no spaces", `password:="` + goDeclValue + `"`, goDeclValue},
		{"byte slice", `secret := []byte("` + goDeclValue + `")`, goDeclValue},
		{"suffixed name", `DB_PASSWORD_PROD := "` + goDeclValue + `"`, goDeclValue},
		{"nested JSON", `{"text":"password := \"` + goDeclValue + `\""}`, goDeclValue},
		{"authorization basic", `authorization := "Basic ` + goDeclBasic + `"`, goDeclBasic},
		{"authorization token", `authorization := "Token ` + goDeclToken + `"`, goDeclToken},
	} {
		t.Run(c.name, func(t *testing.T) { wantRedacted(t, c.in, c.value) })
	}
}

// The value nested in a composite literal is redacted today and must stay so.
func TestRedactKeepsRemovingValuesNestedInAGoDeclaration(t *testing.T) {
	wantRedacted(t, `token := &oauth2.Token{AccessToken: "`+goDeclValue+`"}`, goDeclValue)
}

// The same names with '=' are redacted, so only the separator differs.
func TestRedactRemovesGoAssignmentValues(t *testing.T) {
	wantRedacted(t, `password = "`+goDeclValue+`"`, goDeclValue)
	wantRedacted(t, `DB_PASSWORD_PROD = "`+goDeclValue+`"`, goDeclValue)
	wantRedacted(t, `authorization = "Basic `+goDeclBasic+`"`, goDeclBasic)
	wantRedacted(t, `authorization = "Token `+goDeclToken+`"`, goDeclToken)
}

// A conversion goes with the literal inside it, a one-line backtick string goes
// whole from 6 characters on, and an Authorization header keeps its name and
// scheme.
func TestRedactGoDeclarationExactOutput(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`secret := []byte("` + goDeclValue + `")`, "[REDACTED])"},
		{`secret := [32]byte([]byte("` + goDeclValue + `"))`, "[REDACTED]))"},
		{`secret := []rune("` + goDeclValue + `")`, "[REDACTED])"},
		{`password := string("` + goDeclValue + `")`, "[REDACTED])"},
		{`DB_PASSWORD_PROD := []byte("` + goDeclValue + `")`, "DB_[REDACTED])"},
		{"jwtSecret := []byte(`" + goDeclValue + "`)", "jwt[REDACTED])"},
		{`password := "correct horse ` + `battery"`, "[REDACTED]"},
		{"password := `the quick brown fox`", "[REDACTED]"},
		{"password := `a\"b;c}d,e f`", "[REDACTED]"},
		{"password:=`$ecret pass,word`", "[REDACTED]"},
		{"secret := []byte(`Tr0ub4dor," + "and-3-xyz`)", "[REDACTED])"},
		{"password := `the quick brown fox` + suffix", "[REDACTED] + suffix"},
		{`password := "abc` + `123"`, "[REDACTED]"},
		{`password := "abc12"`, `password := "abc12"`},
		{"password := `ab cde`", "[REDACTED]"},
		{"password := `ab cd`", "password := `ab cd`"},
		{`authorization := "Basic ` + goDeclBasic + `"`, `authorization := "Basic [REDACTED]"`},
		{`authorization := "Token ` + goDeclToken + `"`, `authorization := "Token [REDACTED]"`},
	} {
		t.Run(c.in, func(t *testing.T) { wantExact(t, c.in, c.want) })
	}
}

// Every keyword name in lower and upper case, and every upper-case suffixed
// name, before ':=' with a quoted value and a backtick string.
func TestRedactRemovesEveryKeywordAfterAGoDeclaration(t *testing.T) {
	var names []string
	for _, name := range []string{
		"api_key", "apikey", "api-key", "api_token", "access_token", "accessToken",
		"auth_token", "token", "secret_access_key", "private_key", "access_key",
		"account_key", "secret", "password", "passwd", "pwd",
	} {
		names = append(names, name, strings.ToUpper(name))
	}
	names = append(names,
		"API_KEY_X", "APIKEY_X", "API_TOKEN_X", "ACCESS_TOKEN_X", "AUTH_TOKEN_X", "TOKEN_X",
		"SECRET_X", "PRIVATE_KEY_X", "ACCESS_KEY_X", "ACCOUNT_KEY_X", "PASSWORD_X", "PASSWD_X",
		"PWD_X", "PASSWORD2",
	)
	for _, name := range names {
		for _, in := range []string{
			name + ` := "value` + `abc123"`,
			name + `:="value` + `abc123"`,
			name + " := `value," + "abc 123`",
			name + ":=`value," + "abc 123`",
		} {
			t.Run(in, func(t *testing.T) { wantExact(t, in, "[REDACTED]") })
		}
	}
}

// Each declaration after a line break in a JSON string, wrapped up to 4 more
// times.
func TestRedactRemovesGoDeclarationsInNestedJSON(t *testing.T) {
	type object = map[string]string
	for _, c := range []struct{ name, in, gone string }{
		{"password", `password := "` + goDeclValue + `"`, goDeclValue},
		{"byte slice", `secret := []byte("` + goDeclValue + `")`, goDeclValue},
		{"suffixed name", `DB_PASSWORD_PROD := []byte("` + goDeclValue + `")`, goDeclValue},
		{"backtick string", "password := `the quick brown fox`", "quick brown fox"},
		{"backtick string on the next line", "secret := []byte(\n\t`the quick brown fox`)", "quick brown fox"},
		{"authorization basic", `authorization := "Basic ` + goDeclBasic + `"`, goDeclBasic},
	} {
		text := jsonText(t, object{"msg": "log\n" + c.in})
		for depth := range 5 {
			t.Run(fmt.Sprintf("%s depth %d", c.name, depth), func(t *testing.T) {
				wantRedacted(t, text, c.gone)
			})
			text = jsonText(t, object{"msg": text})
		}
	}
}

// Digits alone after an upper-case TOKEN name are a count, as with '='. In
// quotes or inside a conversion they are not.
func TestRedactGoDeclarationDigitRule(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"TOKEN_COUNT := 123456", "TOKEN_COUNT := 123456"},
		// With no spaces the ':' patterns take "=123456" as the value, so this
		// is redacted with or without the ':=' patterns, and stays so.
		{"TOKEN_COUNT:=123456", "[REDACTED]"},
		{`TOKEN_X := "123456"`, "[REDACTED]"},
		{"TOKEN_X := string(123456 )", "[REDACTED] )"},
		{"DB_PASSWORD_PROD := 12345678", "DB_[REDACTED]"},
	} {
		t.Run(c.in, func(t *testing.T) { wantExact(t, c.in, c.want) })
	}
}

// A name before ':=' must not take the inner name as its value and leave the
// secret behind it.
func TestRedactGoDeclarationDoesNotHideTheSecretInItsValue(t *testing.T) {
	for _, in := range []string{
		`token := &oauth2.Token{AccessToken: "` + goDeclValue + `"}`,
		`token := login(password="` + goDeclValue + `")`,
		`secret := Config{Password: "` + goDeclValue + `"}`,
		`TOKEN_RO := fetch(DB_PASSWORD_PROD="` + goDeclValue + `")`,
		`secret := []byte(cfg{Password: "` + goDeclValue + `"})`,
		"token := `x password=\"" + goDeclValue + `"`,
		"token := `x password=\"" + goDeclValue + "\"`",
	} {
		t.Run(in, func(t *testing.T) { wantRedacted(t, in, goDeclValue) })
	}
}

// Counts, empty and nil values, calls and Markdown that mentions ':=' hold no
// secret. In the Markdown the backtick after ':=' closes a code span.
func TestRedactKeepsGoDeclarationsWithoutASecret(t *testing.T) {
	for _, in := range []string{
		"token_count := 123456",
		`token := ""`,
		"token := nil",
		"token, err := client.Token(ctx)",
		"use `token :=`, then `x` here",
		"use `token:=` and then `x` here",
		"**`token :=`** then `x` here",
	} {
		t.Run(in, func(t *testing.T) { wantExact(t, in, in) })
	}
}

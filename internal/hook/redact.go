// Package hook implements what a coding agent's hooks run: loading Kemory
// context when a session starts and saving the session when it ends. Every
// agent integration calls these through `kemory hook`, so recall, capture and
// redaction exist once.
//
// The behaviour matches the Kemory plugin's session-start.sh, capture.sh and
// redact.py, and capture shares the plugin's ~/.kemory/.captured state, so
// a session is never stored twice whichever of the two captured it.
package hook

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The patterns and the algorithm in Redact mirror redact.py in the
// kemory-plugin repository at commit d7f8e2da, plus its BEARER pattern from
// commit 9751203c, its AUTH_BASIC pattern from commit 009131ee, its SUFFIXED
// pattern from commit f91cb31, the quoted-value branch of SECRET from commit
// 900dd20, its '=>' separator from commit 0bed736 and its PuTTY pass
// (_redact_ppk) from commits f58c8c7 and 0bed736. Its redaction of JSON nested
// inside JSON strings (DEEP_SECRET, DEEP_SUFFIXED, the escapes before sk- and
// authorization, and the longer backslash runs) is from commit 1802ea1. Its
// AUTH_TOKEN pattern is from commit 9fb7855, its USER_FLAG pattern from commit
// f18ae8e and its DEEP_USER_FLAG pattern from commit 1802ea1. Its DECLARED and
// SUFFIXED_DECLARED patterns and the ':=' of its AUTH_HEADER are from commit
// 16c48e6, whose passphrase and PASS patterns are not ported. Keep the two in
// step.
// Python's re engine and Go's RE2 differ in a few places, handled like this:
//
//   - RE2 has no lookbehind. STRIPE_KEY's "no lowercase letter right before"
//     rule is a prefix group, and only the key's own group is redacted.
//     AUTH_BASIC's lookbehind (no letter right before "authorization") is a
//     check on the previous rune in authSpans, its lookaheads are the
//     separator branch before "basic" and the shape check in
//     basicCredentialShaped, and authSpans scans the way finditer does.
//     AUTH_TOKEN is handled like AUTH_BASIC, with its own shape check.
//     USER_FLAG is cut at its lookarounds into a userFlag, which tries the
//     pieces in the order Python does. DECLARED's lookarounds around an opening
//     backtick are the two backtick branches of declaredTail.
//   - RE2 rejects repeat counts above 1000, nested counts multiplied, and a
//     pattern that fails to compile panics at package init, which would break
//     every kemory command. The plugin's private-key scan is capped at 16384
//     characters, so it is written in code (redactKeyBlocks), counting
//     characters, not bytes. deepWS has no cap: the plugin's would exceed the
//     limit, and RE2 matches in linear time without one.
//   - Python's \s and \w are Unicode, Go's are ASCII. wsClass and wordClass
//     list the same characters as Python's, so a no-break or em space between
//     a keyword and its value does not let the value through.
//
// Six accepted differences in output remain:
//
//	(a) \b is ASCII in Go, so next to a non-ASCII letter the two disagree:
//	    Go redacts more where such a letter sits right before sk- or a URL
//	    scheme, and less where Python's case folding makes U+017F look like s.
//	(b) Python's (?i) also matches U+0130 and U+0131 for i; Go's does not.
//	(c) A character whose Unicode category differs between the Unicode tables
//	    of Go and of Python is classed differently.
//	(d) \d is ASCII in Go, so a Private-Lines count written in non-ASCII
//	    digits is not a header.
//	(e) The plugin stops 4096 characters into a -u password and leaves the
//	    rest. RE2 refuses that count and needs no cap, so Go redacts it all.
//	(f) For digits with a space before and after inside a conversion
//	    (TOKEN_X := []byte( 123456 )), the plugin stops at the '(' and leaves
//	    the digits; Go redacts them.
const (
	// wsClass is the body of a character class equal to Python's \s.
	wsClass = `\t\n\v\f\r\x1c-\x1f\x85\p{Z}`
	// wordClass is the body of a character class equal to Python's \w.
	wordClass = `\p{L}\p{N}_`
	// afterEscape matches the end of an escape: \n, \r, \t or \uXXXX from JSON,
	// or a percent-escape (%3D). Its last character can be a letter, so \b or a
	// letter check alone refuses a name that follows it.
	afterEscape = `\\[nrt]|\\u[0-9A-Fa-f]{4}|%[0-9A-Fa-f]{2}`
)

// The separator of JSON nested inside JSON strings: each level adds backslashes
// before a quote, and a line break or tab shows as \n, \r or \t. The cap is 32
// because a quote has 1, 3, 7, 15 and 31 backslashes at levels 0 to 4 when the
// logged text has its own quotes. deepSecret and deepSuffixed are their own
// patterns, unioned in Redact: widened inside secret, the separator let an
// escaped name earlier on a line swallow a later password= and leak its value.
const (
	deepWS = `(?:[` + wsClass + `]|\\+[nrt])*`
	// deepNameEnd is what may sit between a name and its separator: the name's
	// closing quote, escaped or not, and whitespace.
	deepNameEnd = `\\{0,32}["']?` + deepWS
	deepSep     = deepNameEnd + `[:=]>?` + deepWS + `\\{0,32}`
)

// secretKeyword is the names that secret and deepSecret look for.
const secretKeyword = `(?:api[_-]?key|api[_-]?token|access[_-]?token|auth[_-]?token|token` +
	`|secret[a-z0-9_-]{0,24}?key|private[_-]?key|access[_-]?key|account[_-]?key` +
	`|secret|password|passwd|pwd)`

// secret matches credential-shaped text. A keyword alone is not enough:
// developer conversations say "token" and "secret" constantly, so a keyword
// only redacts when an assignment and a credential-length value follow. The
// key may be quoted (JSON, YAML, a Python dict), and JSON-escaped text puts a
// backslash before each quote. Names that end in "key" match too:
// SECRET...KEY (up to 24 characters between, so AWS_SECRET_ACCESS_KEY),
// PRIVATE_KEY, ACCESS_KEY and ACCOUNT_KEY. `secret` alone still needs the
// assignment, so "the secret key is stored in vault" is prose. The assignment
// is ':', '=' or '=>' (PHP arrays, Ruby hashes, Perl's fat comma); Go's ':='
// is left to declared. A JavaScript arrow function whose parameter is a
// keyword (`token => token.trim()`) is redacted too: a missed password is
// worse. A quoted value runs to its closing quote, spaces included (a passphrase), and the closing quote is
// redacted with it, as in redact.py; an unquoted one stops at whitespace.
var secret = regexp.MustCompile(`(?i)(` + secretKeyword + `\\?["']?[` + wsClass + `]*[:=]>?[` + wsClass + `]*(?:\\?"[^"\n]{6,256}"|\\?'[^'\n]{6,256}'|\\?["']?[^` + wsClass + `"',;}]{6,})` +
	`|sk-[A-Za-z0-9]{16,}|gh[pousr]_[A-Za-z0-9]{20,}` +
	`|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}` +
	`|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`)

// deepSecret is secret's keyword assignment in nested JSON (see deepSep).
var deepSecret = regexp.MustCompile(`(?i)` + secretKeyword + deepSep + `(?:` + suffixedValue + `)`)

// A private key is secret in its body, not its header, so redactKeyBlocks takes
// the whole block, BEGIN line to END line (PEM, OpenSSH and PGP), as its own
// pass before secret: inside secret, a keyword such as `password=` starts
// earlier than the BEGIN line, wins the leftmost match and eats only
// "-----BEGIN".
var (
	keyBegin = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	// keyEndStart finds where an END line could start; keyEnd then checks it.
	// The split keeps the END search inside the 16 KB window.
	keyEndStart = regexp.MustCompile(`(?i)-----END `)
	keyEnd      = regexp.MustCompile(`(?i)^-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	// keyTail is what follows a BEGIN line with no END line (a truncated
	// paste): base64 runs and PEM/PGP header lines, separated by whitespace or
	// a literal backslash-r/n/t from a JSON-escaped key (up to 32 backslashes,
	// see deepSep; the plugin takes r and n only). The header names are listed
	// on purpose: a general `Name:` would eat ordinary lines.
	keyTail = regexp.MustCompile(`(?i)^(?:(?:[` + wsClass + `]|\\{1,32}[rnt])+(?:[A-Za-z0-9+/=]{16,}` +
		`|(?:Proc-Type|DEK-Info|Version|Comment|Hash|Charset):[^\n]*))*`)
)

// A PuTTY .ppk file has no BEGIN line and its secret is the Private-Lines
// body. The file states the body's length, so redactPuTTY takes the header, the
// next N lines whatever their prefix (indent, '> ', '- ', '// ', line numbers),
// and the Private-MAC (Private-Hash in v1) line if it follows. A line break is
// CR, LF, CRLF or a backslash-r/n escaped with up to 32 backslashes (JSON
// nested in JSON, see deepSep). Up to 8 blank lines (spaces or tabs only)
// after a break are part of it, so a double-spaced paste does not spend the
// count on blank lines. A tab may also show as backslash-t (the plugin takes a
// real tab only). The public lines, Comment and Argon2 headers are not
// secret and stay. The plugin's limits apply:
//   - a header that is missing or states fewer lines than the body leaks the
//     rest;
//   - lines joined by anything else (such as <br>) are one line;
//   - a blank line that holds a prefix ('>' in a quoted reply) is a line;
//   - a paste cut off mid-body, or prose saying 'Private-Lines: N', loses the
//     rest of that line and the next N lines (or the rest of the text).
const (
	puttySpace  = `(?:[ \t]|\\+t)`
	puttyEOL    = `(?:\r?\n|(?:\\{1,32}r)?\\{1,32}n|\\{1,32}r|\r)`
	puttyBreaks = puttyEOL + `(?:` + puttySpace + `{0,64}` + puttyEOL + `){0,8}`
)

var (
	puttyHeader = regexp.MustCompile(`(?i)Private-Lines:` + puttySpace + `*(\d{1,3})\b`)
	puttyBreak  = regexp.MustCompile(puttyBreaks)
	// puttyMAC is anchored: it is matched only right after the last body line.
	puttyMAC = regexp.MustCompile(`(?i)^` + puttyBreaks + `[^\r\n]{0,64}?Private-(?:MAC|Hash):` + puttySpace + `*[0-9a-f]{0,128}`)
)

// keyScanRunes caps the scan for an END line per BEGIN line (a 4096-bit RSA
// key is about 3.3 KB), so a text full of unterminated headers stays cheap.
const keyScanRunes = 16384

// Anthropic and OpenAI project and service keys have dashes and underscores
// after sk-, where secret's sk- branch stops. It is its own pattern and Redact
// takes the union of both patterns' matches: as a branch inside secret it won
// the leftmost match and swallowed a following password=/token=, JWT or PEM
// header, leaking the value. The \b keeps words like task-... and disk-...
// from matching; the key still matches right after an escape (see afterEscape).
// Only group 1, the key, is redacted.
var skDashed = regexp.MustCompile(`(?i)(?:\b|` + afterEscape + `)(sk-[A-Za-z0-9_-]{16,})`)

// A bearer token is RFC 6750's b64token: letters, digits and - . _ ~ + /, then
// optional '=' padding. It is its own pattern, unioned in Redact, for the
// reason given at skDashed: as a branch of secret, a class with '/' and '='
// won the leftmost match and swallowed a following keyword, so "Bearer
// abcdefgh/token=se:cretvalue" leaked ":cretvalue". There is no upper bound on
// the length, since a cap would leave the tail of a long token in the text.
var bearer = regexp.MustCompile(`(?i)bearer[` + wsClass + `]+[` + wordClass + `.~+/=-]{8,}`)

// Vendor key shapes with a fixed prefix. Each is its own pattern, unioned in
// Redact, and not a branch of secret, for the reason given at skDashed. All
// four are case-sensitive: the vendors issue these prefixes in this case only,
// so matching any case catches no real key and would redact long glued
// uppercase constants such as RK_LIVE_ followed by 20 letters.
var (
	// A GitHub fine-grained personal access token. The two length rules keep
	// GITHUB_PAT_... names and github_pat_expiry_warning_threshold out.
	githubPAT = regexp.MustCompile(`github_pat_[A-Za-z0-9]{16,}_[A-Za-z0-9]{32,}`)

	// A Stripe secret or restricted key, live or test. No lowercase letter may
	// sit right before it, so risk_test_... and task_test_... identifiers stay.
	// The key still matches right after an escape (see afterEscape). Only
	// group 1, the key, is redacted.
	stripeKey = regexp.MustCompile(`(?:^|[^a-z]|` + afterEscape + `)` +
		`([sr]k_(?:live|test)_[A-Za-z0-9]{20,})`)

	// A Google API key: AIza and 35 more characters.
	googleAPIKey = regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)

	// A GitLab personal access token. Other GitLab token prefixes are not
	// covered.
	gitlabPAT = regexp.MustCompile(`glpat-[A-Za-z0-9_.-]{20,}`)
)

// urlPassword matches the password in scheme://user:password@host. Only group
// 1 is redacted, so the user and host stay readable. The user runs to the
// first ':' and may contain '@' (user@server:pass@host). The greedy password
// class ends at the last @ before a '/', '?' or '#', so a password containing
// '@' is fully redacted. The scheme is capped at 32 characters: uncapped, the
// scan ran to the end of the text from every word start.
var urlPassword = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]{0,31}://[^` + wsClass + `:/]{0,256}:` +
	`([^` + wsClass + `/?#]{1,256})@`)

// authHeader matches an Authorization header up to its scheme word. authBasic
// and authToken share it, so both take the same spellings. Go's ':=' needs no
// pattern of its own here, since only the credential is redacted.
const authHeader = `(?i)authorization` +
	`(?:(?:\\{0,32}["']?\]?[ \t]{0,16}(?::=|[:=]>?)|\\{0,32}["'][ \t]{0,16},)[ \t]{0,16}\\{0,32}["']?|[ \t]{1,16}\\{0,32}["'])`

// authBasic matches the credential of an "Authorization: Basic <credential>"
// header, which is base64 of user:password and so decodes to a plaintext
// password. The header name is authorization in any case and any spelling that
// ends in it (Proxy-Authorization, HTTP_AUTHORIZATION), also right after an
// escape (see afterEscape). A quote may have up to 32 backslashes before it
// (JSON nested in JSON, see deepSep). The name may be separated
// from the scheme by ':', '=', '=>' or ':=', with quotes, JSON escapes and a
// closing ']' between (a header map, setRequestProperty("N", "Basic ..."),
// proxy_set_header N "Basic ..."). Only group 1, the credential, is redacted,
// so the name and the scheme stay readable. It is its own pattern, unioned in
// Redact, for the reason given at skDashed: as a branch of secret it would win
// the leftmost match and swallow a following password=. A credential that
// starts with '$', '<' or '{' is a template placeholder ($CREDS,
// <credentials>, {token}), not a credential. Match with authBasicSpans, not FindAll: it adds the letter
// check and the shape check, which RE2 cannot express.
var authBasic = regexp.MustCompile(authHeader +
	`basic[ \t]{1,16}` +
	`([^` + wsClass + `"'\\,;$<{][^` + wsClass + `"'\\,;]{5,511})`)

// authToken matches the credential of an "Authorization: Token <credential>"
// header (Django REST Framework, GitHub's classic tokens), as authBasic does
// for Basic. Only group 1, the credential, is redacted. It has no upper bound,
// since a cap would leave the tail of a long token in the text.
var authToken = regexp.MustCompile(authHeader +
	`token[ \t]{1,16}` +
	`([^` + wsClass + `"'\\,;$<{][^` + wsClass + `"'\\,;]{5,})`)

// tokenShape matches the text after "token " when it looks like a credential.
// The rule is narrower than Basic's, because "token" starts ordinary sentences:
// a digit, '=', a ':' with more after it, or a lowercase letter followed later
// by an uppercase one, so "token expired:" and "token missing/invalid" stay.
var tokenShape = regexp.MustCompile(`^(?:[^` + wsClass + `"'\\,;]{0,511}(?:[0-9=]|:[^` + wsClass + `"'\\,;])` +
	`|[^` + wsClass + `"'\\,;a-z]{0,511}[a-z][^` + wsClass + `"'\\,;A-Z]{0,510}[A-Z])`)

var (
	// asciiLetter holds one letter, with Go's case folding: it matches U+017F
	// and U+212A too, as Python's case-insensitive [a-z] does.
	asciiLetter = regexp.MustCompile(`(?i)^[a-z]$`)
	// wsRune holds one character of wsClass.
	wsRune = regexp.MustCompile(`^[` + wsClass + `]$`)
	// endsInEscape reports whether text ends in an escape.
	endsInEscape = regexp.MustCompile(`(?i)(?:` + afterEscape + `)$`)
)

// basicRunes caps the credential run that basicCredentialShaped looks at: the
// plugin's lookahead reaches 512 characters in and then up to 511 further.
const basicRunes = 1023

// escapeBytes is the length of the longest escape, \uXXXX.
const escapeBytes = 6

// authBasicSpans returns the credential span of each Basic header.
func authBasicSpans(text string) [][2]int {
	return authSpans(authBasic, basicCredentialShaped, text)
}

// authSpans returns the credential span of each match of p, which is authBasic
// or authToken, when shaped accepts the text from the credential on. It scans
// the way Python's finditer does. After a kept match the scan resumes at its
// end, so a credential that ends right before the next header does not hide it;
// after a rejected one it resumes one character past the match start, so a
// header inside the rejected match's credential is still found. FindAll cannot
// do the second: it resumes at the end of every match, kept or not.
func authSpans(p *regexp.Regexp, shaped func(string) bool, text string) [][2]int {
	var spans [][2]int
	pos := 0
	for pos < len(text) {
		m := p.FindStringSubmatchIndex(text[pos:])
		if m == nil {
			break
		}
		start, credStart, credEnd := pos+m[0], pos+m[2], pos+m[3]
		// A letter right before "authorization" makes it part of a longer word,
		// unless it ends an escape. Both checks read the whole text, not
		// text[pos:].
		_, size := utf8.DecodeLastRuneInString(text[:start])
		ownWord := size == 0 || !asciiLetter.MatchString(text[start-size:start]) ||
			endsInEscape.MatchString(text[max(0, start-escapeBytes):start])
		if ownWord && shaped(text[credStart:]) {
			spans = append(spans, [2]int{credStart, credEnd})
			pos += m[1]
			continue
		}
		_, size = utf8.DecodeRuneInString(text[start:])
		pos = start + size
	}
	return spans
}

// basicCredentialShaped reports whether the text after "basic " looks like a
// credential and not a word: s is the text from the credential's first
// character. Take the run up to the first whitespace, quote, backslash, comma
// or semicolon. The run is shaped when one of its first 512 characters is a
// digit or one of + / = : @ ! # % & *, or when its first lowercase ASCII
// letter is within the first 512 characters and an uppercase one follows it
// within 511 more. That keeps "Authorization: Basic authentication is weak"
// and "Basic YOUR_CREDENTIALS_HERE" as prose, and keeps base64 and user:pass.
func basicCredentialShaped(s string) bool {
	lower := -1
	i := 0
	for _, r := range s {
		if i >= basicRunes || strings.ContainsRune(`"'\,;`, r) || wsRune.MatchString(string(r)) {
			break
		}
		if i < 512 && (r >= '0' && r <= '9' || strings.ContainsRune("+/=:@!#%&*", r)) {
			return true
		}
		if lower < 0 && r >= 'a' && r <= 'z' && i < 512 {
			lower = i
		}
		if lower >= 0 && i > lower && i <= lower+511 && r >= 'A' && r <= 'Z' {
			return true
		}
		i++
	}
	return false
}

// suffixed matches an upper-case secret name that carries a suffix, such as
// DB_PASSWORD_PROD=..., SECRET_KEY_BASE=... or GITHUB_TOKEN_RO=..., which
// secret misses because only "_" "-" and letters-then-separator may follow its
// keyword. It mirrors SUFFIXED in redact.py (kemory-plugin commit f91cb31, with
// the '=>' separator of commit 0bed736); deepSuffixed is the same with the
// nested-JSON separator, deepSep, and suffixedDeclared the same for Go's ':='
// (see declaredTail). Each is its own pattern, unioned in
// Redact, and not a branch of secret: secret is case-insensitive, and the
// plugin keeps token_count: 123456 and db_password_prod=... as config. The
// keywords and the suffix are therefore upper-case only, with no (?i).
// The whole match is redacted, from the keyword to the end of the value.
//
// The plugin skips a TOKEN-family value of 1-64 digits (TOKEN_COUNT=123456)
// with a negative lookahead, which RE2 lacks. Group 1 captures the TOKEN
// keyword and group 2 its value, and suffixedSpans rejects the match in code.
// Python's optional '\' and '>' of the separator backtrack into the value
// when the digits follow them, so TOKEN_X=\123456 and TOKEN_COUNT=>123456 are
// redacted there: the rejection does not apply when the byte before the value
// is '\' or '>'. deepSep backtracks into an escaped line break the same way, so
// the rejection does not apply after \n, \r or \t either. Digits inside a
// conversion (suffixedDeclared) are not rejected. After a rejection the scan
// resumes one character past the match start, as finditer does.
const (
	suffixedSuffix = `(?:[0-9]{1,4}(?:_[A-Z0-9]{1,16}){0,6}|(?:_[A-Z0-9]{1,16}){1,6})`
	suffixedSep    = `\\?["']?[` + wsClass + `]*[:=]>?[` + wsClass + `]*\\?`
	suffixedValue  = `"[^"\n]{6,256}"|'[^'\n]{6,256}'|["']?[^` + wsClass + `"',;}]{6,}`
)

var (
	suffixed     = suffixedPattern(suffixedSep + `(` + suffixedValue + `)`)
	deepSuffixed = suffixedPattern(deepSep + `(` + suffixedValue + `)`)
)

// suffixedPattern builds a suffixed-name pattern from tail, which matches what
// follows the suffix: the separator and the value. The first group in tail must
// be the value, which makes it group 2 of the TOKEN branch.
func suffixedPattern(tail string) *regexp.Regexp {
	return regexp.MustCompile(`(API_?TOKEN|ACCESS_?TOKEN|AUTH_?TOKEN|TOKEN)` + suffixedSuffix + tail +
		`|(?:API_?KEY|PRIVATE_?KEY|ACCESS_?KEY|ACCOUNT_?KEY|SECRET|PASSWORD|PASSWD|PWD)` + suffixedSuffix + tail)
}

// Go's short variable declaration, name := value. declared and suffixedDeclared
// are their own patterns, unioned in Redact, because ':=' added to the
// separators above loses redactions: in token := &oauth2.Token{AccessToken: "..."}
// the match would start at the outer name, take 'AccessToken:' and leave the
// value. One set covers plain text and JSON nested in JSON (see deepSep).
//
// The value may sit inside a []byte(...), [N]byte(...), []rune(...) or
// string(...) conversion, two deep. A one-line backtick string goes whole when
// its opening backtick follows whitespace or '(', or is followed by a character
// that starts a value (password:=`x y`). That keeps out the Markdown
// `token :=`, then `x`, where the backtick after ':=' closes a code span.
//
// Still not covered after ':=' (the plugin leaks all of these too). Some come
// back as [REDACTED] with secret text still beside it:
//   - a literal that is not directly after ':=' or inside one of those
//     conversions: in any other call or in parentheses (aws.String("..."),
//     ("...")), in a composite literal ([]string{"..."}, and the byte literal
//     []byte{0x68, 0x75, ...}, which keeps every byte after the first), or
//     after a '+';
//   - several names at once (user, password := "a", "b");
//   - a backtick string over several lines or over 256 characters;
//   - a backtick string right after ':=', or after an escaped \n or \t in JSON,
//     that starts with a character outside [wordClass$@#%&^+=~], such as
//     ! * ( . - or /, and holds a space, comma, quote, ; or }:
//     password:=`!<value> x,y tail` gives [REDACTED] x,y tail`;
//   - a second declaration right after a bare one (token :=, line break,
//     password := "..."): the first match takes the word password as its value.
const (
	goConversion = `(?:\[[0-9]{0,8}\](?:byte|rune)|string)\(`
	// declaredTail matches what follows the name. Its one group is a quoted or
	// bare value; a backtick string is in no group.
	declaredTail = deepNameEnd + `:=` +
		// A backtick string after whitespace or '('.
		`(?:(?:` + deepWS + `[` + wsClass + `]` +
		`|` + deepWS + `\\{0,32}(?:` + goConversion + deepWS + `)?` + goConversion + `(?:` + deepWS + `[` + wsClass + `])?)` +
		"`[^`\\n]{6,256}`" +
		// Or one that starts like a value, or any other value.
		`|` + deepWS + `\\{0,32}(?:(?:` + goConversion + deepWS + `){1,2}\\{0,32})?` +
		"(?:`[" + wordClass + "$@#%&^+=~][^`\\n]{5,255}`|(" + suffixedValue + ")))"
)

var (
	declared         = regexp.MustCompile(`(?i)` + secretKeyword + declaredTail)
	suffixedDeclared = suffixedPattern(declaredTail)
)

// digitsOnly reports whether s is 1-64 ASCII digits and nothing else.
func digitsOnly(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// afterLineEscape reports whether s ends in \n, \r or \t.
func afterLineEscape(s string) bool {
	n := len(s)
	return n >= 2 && s[n-2] == '\\' && strings.IndexByte("nrt", s[n-1]) >= 0
}

// suffixedSpans returns the span of each kept match of p, which is suffixed,
// deepSuffixed or suffixedDeclared, scanning the way Python's finditer does:
// after a kept match at its end, after a rejected one one byte past its start.
// FindAll cannot do the second.
func suffixedSpans(p *regexp.Regexp, text string) [][2]int {
	var spans [][2]int
	pos := 0
	for pos < len(text) {
		m := p.FindStringSubmatchIndex(text[pos:])
		if m == nil {
			break
		}
		start, end := pos+m[0], pos+m[1]
		// Group 2 is a TOKEN name's value, unset for a backtick string.
		if m[4] >= 0 {
			valStart := pos + m[4]
			// A '(' between the name and the value opens a conversion.
			if digitsOnly(text[valStart:pos+m[5]]) && !strings.Contains(text[start:valStart], "(") &&
				text[valStart-1] != '\\' && text[valStart-1] != '>' && !afterLineEscape(text[:valStart]) {
				pos = start + 1
				continue
			}
		}
		spans = append(spans, [2]int{start, end})
		pos = end
	}
	return spans
}

// A userFlag matches the password in a user:password argument of -u, -U, --user
// or --proxy-user (curl and the like), on any command: aliases, $CURL and prose
// leak it too. It is USER_FLAG in redact.py cut at its lookarounds, which RE2
// lacks. The flag ends a short cluster (-sSu), takes spaces, '=' or list commas
// before the value, or has it glued on (-uadmin:pw). Only the password is
// redacted, so the flag and the user name stay readable.
//
// Left alone: uid:gid numbers, and in place of the password a '//' (URL) or a
// reference ($(...), ${...}, a whole $UPPER_CASE, <name>, {name}). Any command's
// -u counts, so the text after the first ':' also goes from harmless values such
// as docker's -u node:node or rsync -avu host:/path. The plugin's limits apply,
// and these still pass: a key as the user name with an empty password, an
// all-digit pair, a password shaped like one of the references above or starting
// with '//', unusual quoting or backslash escapes, other joins (a line break, a
// space after '='), a value glued to a cluster, more than 8 letters before the u
// and a user name over 256 characters.
type userFlag struct {
	// flags match a flag up to its value, which starts at the one empty group
	// that matched: first a flag and a separator, then a glued value.
	flags []*regexp.Regexp
	// ids matches a uid:gid pair in place of the value.
	ids *regexp.Regexp
	// ref matches a URL or a reference in place of the password.
	ref *regexp.Regexp
	// values are the ways to quote the pair, in the order they are tried: head
	// matches up to the ':' and password what follows, all of which goes.
	values []userFlagValue
}

type userFlagValue struct{ head, password *regexp.Regexp }

var (
	plainUserFlag = newUserFlag(`\\`, `\\?`, `[`+wsClass+`]{0,16}`)
	// deepUserFlag is plainUserFlag for JSON nested in JSON (see deepSep): up to
	// 32 backslashes before the argument's quotes, and escaped line breaks in a
	// list. Redact takes the union, so plainUserFlag's matches stay as they are.
	deepUserFlag = newUserFlag(`\\{1,32}`, `\\{0,32}`, `(?:[`+wsClass+`]|\\{1,32}[nrt]){0,16}`)

	// userFlagStart finds where a flag could start.
	userFlagStart = regexp.MustCompile(`-(?:[A-Za-z0-9]{0,8}[uU]|-(?:proxy-)?user)`)
	// wordOrDash holds one character that makes a flag the tail of a word.
	wordOrDash = regexp.MustCompile(`^[` + wordClass + `-]$`)
)

// newUserFlag builds a userFlag. esc is the backslashes an escaped double quote
// must have, opt the ones a quote may have, and gap the space after a comma in an
// argument list.
func newUserFlag(esc, opt, gap string) userFlag {
	const argEnd = `(?:[` + wsClass + `"'` + "`" + `\\]|$)`
	at := func(p string) *regexp.Regexp { return regexp.MustCompile(`^(?:` + p + `)`) }
	return userFlag{
		flags: []*regexp.Regexp{
			// A quote glued to the flag must be followed by a user name
			// character, or the closing quote of "-u" would read as an opening
			// one and take the prose after it.
			at(`(?:-[A-Za-z0-9]{0,8}[uU]|--(?:proxy-)?user)` +
				`(?:(?:[ \t]{1,16}|=)()|` + opt + `["'][ \t]{0,16},` + gap + `()` + opt + `["']` +
				`|()` + opt + `["'][` + wordClass + `$.@%+-])`),
			at(`-[uU]()[A-Za-z0-9$:]`),
		},
		ids: at(opt + `["']?[0-9]{1,10}:[0-9]{1,10}` + argEnd),
		ref: at(`//|` + opt + `["']?(?:\$[({]` +
			`|(?:\$[A-Z_][A-Z0-9_]{0,63}|<[^<>` + wsClass + `]{1,64}>|\{[^{}` + wsClass + `]{1,64}\})` + argEnd + `)`),
		values: []userFlagValue{
			// user:password inside one pair of quotes.
			{at(esc + `"[^":\n]{0,256}:`), at(`[^"\n]+`)},
			{at(`"[^":\n]{0,256}:`), at(`(?:\\.|[^"\\\n])+`)},
			{at(`\\?'[^':\n]{0,256}:`), at(`[^'\n]+`)},
			// No quote around the pair; the user name, the password or both may
			// have their own. The \"...\" form comes before \\. here, or \\.
			// takes the opening \" and a JSON-escaped quoted password loses only
			// its first word. The password's own \" keeps one backslash at any
			// depth: \\. takes the others in pairs.
			{
				at(`(?:` + esc + `"[^":\n]{0,256}` + esc + `"|"[^":\n]{0,256}"|'[^':\n]{0,256}')?` +
					`[^` + wsClass + `:"'` + "`" + `]{0,256}:`),
				at(`(?:\\"[^"\n]+\\"|"(?:\\.|[^"\\\n])+"|'[^'\n]+'|\\.|[^` + wsClass + `"'` + "`" + `\\])+`),
			},
		},
	}
}

// spans returns the span of each password, scanning the way Python's finditer
// does: after a match at its end, after a rejected flag one byte past its start.
func (f userFlag) spans(text string) [][2]int {
	var spans [][2]int
	pos := 0
	for {
		m := userFlagStart.FindStringIndex(text[pos:])
		if m == nil {
			return spans
		}
		start := pos + m[0]
		pos = start + 1
		// The flag must not be the tail of a longer word; it may follow an
		// escaped line break or tab.
		_, size := utf8.DecodeLastRuneInString(text[:start])
		if size > 0 && wordOrDash.MatchString(text[start-size:start]) && !afterLineEscape(text[:start]) {
			continue
		}
		if span, ok := f.match(text, start); ok {
			spans = append(spans, span)
			pos = span[1]
		}
	}
}

// match returns the span of the password when a flag starts at start.
func (f userFlag) match(text string, start int) ([2]int, bool) {
	for _, flag := range f.flags {
		m := flag.FindStringSubmatchIndex(text[start:])
		if m == nil {
			continue
		}
		value := start + slices.Max(m[2:]) // the groups that did not match are -1
		if f.ids.MatchString(text[value:]) {
			continue
		}
		for _, v := range f.values {
			head := v.head.FindStringIndex(text[value:])
			if head == nil {
				continue
			}
			at := value + head[1]
			if f.ref.MatchString(text[at:]) {
				continue
			}
			if p := v.password.FindStringIndex(text[at:]); p != nil {
				return [2]int{at, at + p[1]}, true
			}
		}
	}
	return [2]int{}, false
}

const placeholder = "[REDACTED]"

// Redact replaces credential-shaped substrings with a placeholder.
func Redact(text string) string {
	// Private keys go first, as their own passes: BEGIN/END blocks, then PuTTY
	// private lines. Then the union of the matches of secret, deepSecret,
	// declared, bearer and three vendor key patterns, the key group of skDashed
	// and stripeKey, the password group of urlPassword, the credential groups of
	// authBasic and authToken, the kept matches of suffixed, deepSuffixed and
	// suffixedDeclared, and the passwords of plainUserFlag and deepUserFlag.
	// Overlapping spans merge into one placeholder.
	text = redactPuTTY(redactKeyBlocks(text))
	var spans [][2]int
	for _, p := range []*regexp.Regexp{secret, deepSecret, declared, bearer, githubPAT, googleAPIKey, gitlabPAT} {
		for _, m := range p.FindAllStringIndex(text, -1) {
			spans = append(spans, [2]int{m[0], m[1]})
		}
	}
	for _, p := range []*regexp.Regexp{skDashed, stripeKey, urlPassword} {
		for _, m := range p.FindAllStringSubmatchIndex(text, -1) {
			spans = append(spans, [2]int{m[2], m[3]})
		}
	}
	spans = append(spans, authBasicSpans(text)...)
	spans = append(spans, authSpans(authToken, tokenShape.MatchString, text)...)
	spans = append(spans, suffixedSpans(suffixed, text)...)
	spans = append(spans, suffixedSpans(deepSuffixed, text)...)
	spans = append(spans, suffixedSpans(suffixedDeclared, text)...)
	spans = append(spans, plainUserFlag.spans(text)...)
	spans = append(spans, deepUserFlag.spans(text)...)
	sort.Slice(spans, func(i, j int) bool {
		if spans[i][0] != spans[j][0] {
			return spans[i][0] < spans[j][0]
		}
		return spans[i][1] < spans[j][1]
	})
	var merged [][2]int
	for _, s := range spans {
		if n := len(merged); n > 0 && s[0] < merged[n-1][1] {
			merged[n-1][1] = max(merged[n-1][1], s[1])
		} else {
			merged = append(merged, s)
		}
	}
	var out strings.Builder
	pos := 0
	for _, s := range merged {
		out.WriteString(text[pos:s[0]])
		out.WriteString(placeholder)
		pos = s[1]
	}
	out.WriteString(text[pos:])
	return out.String()
}

// redactKeyBlocks replaces each private-key block with the placeholder. A
// block runs from its BEGIN line to the first END line that starts within
// keyScanRunes characters of the BEGIN line's end. Without one it is the BEGIN
// line plus the base64 and header lines that follow. Scanning resumes after
// each replaced block, so a BEGIN line inside one is not looked at again.
func redactKeyBlocks(text string) string {
	var out strings.Builder
	cursor := 0
	for {
		loc := keyBegin.FindStringIndex(text[cursor:])
		if loc == nil {
			break
		}
		start, beginEnd := cursor+loc[0], cursor+loc[1]
		end := keyBlockEnd(text, beginEnd)
		out.WriteString(text[cursor:start])
		out.WriteString(placeholder)
		cursor = end
	}
	if cursor == 0 {
		return text
	}
	out.WriteString(text[cursor:])
	return out.String()
}

// keyBlockEnd returns where the block whose BEGIN line ends at beginEnd ends.
func keyBlockEnd(text string, beginEnd int) int {
	limit := beginEnd
	for n := 0; n < keyScanRunes && limit < len(text); n++ {
		_, size := utf8.DecodeRuneInString(text[limit:])
		limit += size
	}
	// An END line may start at the limit and end past it.
	window := text[beginEnd:min(len(text), limit+len("-----END "))]
	for _, c := range keyEndStart.FindAllStringIndex(window, -1) {
		start := beginEnd + c[0]
		if start > limit {
			break
		}
		if m := keyEnd.FindStringIndex(text[start:]); m != nil {
			return start + m[1]
		}
	}
	return beginEnd + keyTail.FindStringIndex(text[beginEnd:])[1]
}

// redactPuTTY replaces each PuTTY key's Private-Lines header, body and MAC line
// with the placeholder. Each search starts where the last one stopped, so the
// pass stays linear in a text full of headers.
func redactPuTTY(text string) string {
	var out strings.Builder
	cursor := 0
	for {
		m := puttyHeader.FindStringSubmatchIndex(text[cursor:])
		if m == nil {
			break
		}
		start, end := cursor+m[0], cursor+m[1]
		// The pattern allows 1 to 3 ASCII digits only, so Atoi cannot fail.
		lines, _ := strconv.Atoi(text[cursor+m[2] : cursor+m[3]])
		// The body ends where the break after its last line starts, or with the
		// text when there are fewer lines.
		if lines > 0 {
			if breaks := puttyBreak.FindAllStringIndex(text[end:], lines+1); len(breaks) > lines {
				end += breaks[lines][0]
			} else {
				end = len(text)
			}
		}
		if mac := puttyMAC.FindStringIndex(text[end:]); mac != nil {
			end += mac[1]
		}
		out.WriteString(text[cursor:start])
		out.WriteString(placeholder)
		cursor = end
	}
	if cursor == 0 {
		return text
	}
	out.WriteString(text[cursor:])
	return out.String()
}

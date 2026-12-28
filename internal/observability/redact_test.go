package observability

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRedact(t *testing.T) {
	tests := []struct{ name, in, secret string }{
		{"bearer", "Authorization: Bearer abc.def-ghi_jkl", "abc.def-ghi_jkl"},
		{"basic", "Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{"opaque token scheme", "Authorization: token 0a1b2c3d4e", "0a1b2c3d4e"},
		{"classic PAT", "push with ghp_0123456789abcdef failed", "0123456789abcdef"},
		{"installation token", "ghs_0123456789abcdef", "0123456789abcdef"},
		{"fine-grained PAT", "github_pat_11ABC_defghij", "11ABC_defghij"},
		{"Anthropic key", "sk-ant-api03-abcdefgh", "abcdefgh"},
		{"Gemini key", "key=AIzaSyA1234567890abcdefg", "SyA1234567890abcdefg"},
		{"Gemini auth key", "AQ.Ab8RN6abcdefghijklmnopqrst", "Ab8RN6abcdefghij"},
		{"JWT", "eyJhbGciOiJ.eyJzdWIiOiIx.c2lnbmF0dXJl", "eyJzdWIiOiIx"},
		{"env assignment", `API_KEY="supersecretvalue"`, "supersecretvalue"},
		{"URL userinfo", "clone https://user:hunter2@github.com/a/b.git", "hunter2"},
		{"URL userinfo with @", "postgres://u:p@ss@db/x", "ss@"},
		{"PEM", "-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY----- done", "MIIEow"},
		{"unterminated PEM", "-----BEGIN PRIVATE KEY-----\nMIIEow", "MIIEow"},
		{"second PEM unterminated", "-----BEGIN A-----\nx\n-----END A-----\n-----BEGIN B-----\nMIIEow", "MIIEow"},
		{"malformed trailer", "-----BEGIN A-----\nMIIEow\n-----END", "MIIEow"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Redact(tt.in)
			if strings.Contains(got, tt.secret) || !strings.Contains(got, Redacted) {
				t.Errorf("Redact(%q) = %q", tt.in, got)
			}
		})
	}
	const plain = "interaction used total_tokens: 123456789 of max_total_tokens: 200000000 with basic functionality at https://github.com/a/b"
	if got := Redact(plain); got != plain {
		t.Errorf("over-redacted: %q", got)
	}
}

func TestSanitizeErrorSummary(t *testing.T) {
	got := SanitizeErrorSummary(strings.Repeat("é", MaxErrorSummaryRunes+10))
	if utf8.RuneCountInString(got) != MaxErrorSummaryRunes || !utf8.ValidString(got) {
		t.Errorf("got %d runes", utf8.RuneCountInString(got))
	}
	straddling := strings.Repeat("a", MaxErrorSummaryRunes-6) + " ghp_0123456789abcdef"
	if got := SanitizeErrorSummary(straddling); strings.Contains(got, "ghp_") {
		t.Errorf("token prefix survived truncation: %q", got)
	}
	if got := SanitizeErrorSummary(" ok\xff "); got != "ok\uFFFD" {
		t.Errorf("got %q", got)
	}
}

func TestSanitizeInspect(t *testing.T) {
	var raw map[string]any
	in := `{"id":"v1_x","status":"failed","system_instruction":"private prompt",
	  "error":{"message":"bad key AIzaSyA1234567890abcdefg","code":400},
	  "usage":{"total_tokens":5},
	  "steps":[{"n":1},{"n":2},{"authorization":"short","env":{"A":"b"},"token":"t","ok":true,"nil":null}]}`
	if err := json.Unmarshal([]byte(in), &raw); err != nil {
		t.Fatal(err)
	}
	deep := any("x")
	for range maxInspectDepth + 2 {
		deep = []any{deep}
	}
	raw["outputs"] = []any{deep, struct{}{}}
	b, err := json.Marshal(SanitizeInspect(raw, 2))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, bad := range []string{"private prompt", "AIza", "short", `"b"`, `"n":1`, `"x"`} {
		if strings.Contains(got, bad) {
			t.Errorf("%q survived: %s", bad, got)
		}
	}
	for _, want := range []string{`"total_tokens":5`, `"n":2`, `"code":400`, `"ok":true`} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lost: %s", want, got)
		}
	}
}

// secretBody maps fuzz bytes onto a distinctive token-safe alphabet.
func secretBody(seed []byte) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := []byte("Zq7Kx9Wv3Jt5Ym1Rn8Pd2Ls6")
	for i, c := range seed {
		b[i%len(b)] = alphabet[(int(c)+i)%len(alphabet)]
	}
	return string(b)
}

func FuzzRedactSecrets(f *testing.F) {
	f.Add("", "", []byte("seed"))
	f.Add("-----BEGIN A-----END ", "-----BEGIN", []byte{1, 2, 3})
	f.Add("https://x:", "@host é", []byte{9})
	f.Add(strings.Repeat("é", MaxErrorSummaryRunes-3), "世界", []byte{4})
	f.Fuzz(func(t *testing.T, prefix, suffix string, seed []byte) {
		body := secretBody(seed)
		if strings.Contains(prefix, body) || strings.Contains(suffix, body) {
			t.Skip()
		}
		for _, secret := range []string{
			"Bearer " + body,
			"ghp_" + body,
			"ghs_" + body,
			"github_pat_" + body,
			"AIza" + body,
			"sk-ant-" + body,
			"-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n-----END RSA PRIVATE KEY-----",
			"https://user:" + body + "@example.com/repo",
		} {
			in := prefix + secret + suffix
			if got := Redact(in); strings.Contains(got, body) || !utf8.ValidString(got) {
				t.Fatalf("secret survived: Redact(%q) = %q", in, got)
			}
			sum := SanitizeErrorSummary(in)
			if strings.Contains(sum, body) || !utf8.ValidString(sum) || utf8.RuneCountInString(sum) > MaxErrorSummaryRunes {
				t.Fatalf("bad summary for %q: %q", in, sum)
			}
		}
	})
}

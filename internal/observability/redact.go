package observability

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// Redacted replaces every secret.
	Redacted = "[REDACTED]"
	// MaxErrorSummaryRunes caps error_summary.
	MaxErrorSummaryRunes = 512

	maxInspectDepth = 12
)

var (
	urlUserinfo = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/?#\s"'<>]*@`)
	secretRules = []struct {
		re   *regexp.Regexp
		repl string
	}{
		{urlUserinfo, "${1}" + Redacted + "@"},
		{regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?(?:basic|bearer|token)\s+)[^\s"',]{4,}`), "${1}" + Redacted},
		{regexp.MustCompile(`(?i)(bearer[\s:=]+)[A-Za-z0-9._~+/=-]{8,}`), "${1}" + Redacted},
		{regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{4,}`), Redacted},
		{regexp.MustCompile(`github_pat_[A-Za-z0-9_]{4,}`), Redacted},
		{regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{4,}`), Redacted},
		{regexp.MustCompile(`AIza[A-Za-z0-9_-]{10,}`), Redacted},
		{regexp.MustCompile(`AQ\.[A-Za-z0-9_-]{20,}`), Redacted},
		{regexp.MustCompile(`ya29\.[A-Za-z0-9_-]{10,}`), Redacted},
		{regexp.MustCompile(`eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`), Redacted},
		{regexp.MustCompile(`(?i)((?:api[_-]?key|token|secret|password|passwd)["']?\s*[:=]\s*["']?)[^\s"',;&\[]{8,}`), "${1}" + Redacted},
	}
	sensitiveKey = regexp.MustCompile(`(?i)(authorization|cookie|password|passwd|secret|api[_-]?key|private[_-]?key|(^|[_-])token$|^env$)`)
)

// Redact removes tokens, keys, PEM blocks, and URL userinfo from s.
// The result is always valid UTF-8.
func Redact(s string) string {
	s = redactPEM(strings.ToValidUTF8(s, "\uFFFD"))
	for _, r := range secretRules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}

// redactPEM drops everything from the first BEGIN marker through the last END
// marker, or through the end of s when a block is unterminated.
func redactPEM(s string) string {
	begin := strings.Index(s, "-----BEGIN")
	if begin < 0 {
		return s
	}
	end := strings.LastIndex(s, "-----END")
	if end < begin || strings.LastIndex(s, "-----BEGIN") > end {
		return s[:begin] + Redacted
	}
	rest := s[end+len("-----END"):]
	closing := strings.Index(rest, "-----")
	if closing < 0 {
		return s[:begin] + Redacted
	}
	return s[:begin] + Redacted + rest[closing+len("-----"):]
}

// SanitizeErrorSummary redacts s and caps it at MaxErrorSummaryRunes without
// splitting a rune.
func SanitizeErrorSummary(s string) string {
	// Redact first so a secret cannot be cut into an unrecognizable prefix.
	s = strings.TrimSpace(Redact(s))
	if utf8.RuneCountInString(s) <= MaxErrorSummaryRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == MaxErrorSummaryRunes {
			return s[:i]
		}
		n++
	}
	return s
}

var inspectFields = []string{"id", "status", "environment_id", "created", "updated", "usage", "error", "errors", "outputs", "steps"}

// SanitizeInspect turns a raw Gemini interaction into a safe diagnostic: only
// known top-level fields, the last tail outputs and steps (0 keeps all), and
// every string redacted and capped.
func SanitizeInspect(raw map[string]any, tail int) map[string]any {
	out := map[string]any{}
	for _, field := range inspectFields {
		v, ok := raw[field]
		if !ok || v == nil {
			continue
		}
		if items, isList := v.([]any); isList && tail > 0 && len(items) > tail && (field == "outputs" || field == "steps") {
			v = items[len(items)-tail:]
		}
		out[field] = sanitizeValue(v, 0)
	}
	return out
}

func sanitizeValue(v any, depth int) any {
	if depth > maxInspectDepth {
		return Redacted
	}
	switch x := v.(type) {
	case string:
		return SanitizeErrorSummary(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeValue(item, depth+1)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			if sensitiveKey.MatchString(k) {
				out[Redact(k)] = Redacted
				continue
			}
			out[Redact(k)] = sanitizeValue(item, depth+1)
		}
		return out
	case nil, bool, float64, int, int64:
		return x
	default:
		return Redacted
	}
}

package prcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/codeindex"
	"github.com/snackpackgames/agent-factory/internal/config"
)

// secretRes match credential formats distinctive enough to block on without tuning.
var secretRes = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"private key", regexp.MustCompile(`-----BEGIN (?:[A-Z]+ )*PRIVATE KEY-----`)},
	{"AWS access key", regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"GitHub token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b`)},
	{"Google API key", regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35}`)},
	{"Anthropic API key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{24,}`)},
	{"Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{20,}`)},
	{"Stripe live key", regexp.MustCompile(`\b[rs]k_live_[A-Za-z0-9]{20,}`)},
}

const maxScanBytes = 1 << 20

// readText returns a regular file's content, or "" when it is missing, special, or huge.
func readText(dir, f string) string {
	full := filepath.Join(dir, filepath.FromSlash(f))
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScanBytes {
		return ""
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	return string(raw)
}

// checkSecrets fails on credentials the change introduces. It never prints the value.
func checkSecrets(rep *Report, in StandardsInput) {
	var hits []string
	for _, f := range uniqueSorted(in.ChangedFiles) {
		head := readText(in.HeadDir, f)
		if head == "" {
			continue
		}
		base := readText(in.BaseDir, f)
		for _, s := range secretRes {
			for _, loc := range s.re.FindAllStringIndex(head, -1) {
				if !strings.Contains(base, head[loc[0]:loc[1]]) {
					hits = append(hits, fmt.Sprintf("%s:%d %s", f, strings.Count(head[:loc[0]], "\n")+1, s.kind))
				}
			}
		}
	}
	if len(hits) > 0 {
		rep.add(Fail, "secrets", "possible credentials: "+strings.Join(hits, ", ")+"; remove them and rotate any that are real")
		return
	}
	rep.add(Pass, "secrets", "no known credential formats added")
}

// checkBoundaries fails on forbidden imports the change introduces and warns about the
// ones already there, so a boundary can be declared before old code is cleaned up.
func checkBoundaries(rep *Report, in StandardsInput) {
	const check = "boundaries"
	if len(in.Standards.Boundaries) == 0 {
		return
	}
	var added, existing []string
	for _, f := range in.HeadFiles {
		if !codeindex.IsSource(f) {
			continue
		}
		before := map[string]bool{}
		var imports []string
		for _, b := range in.Standards.Boundaries {
			if !config.MatchAny(b.Paths, f) {
				continue
			}
			if imports == nil {
				imports = uniqueSorted(codeindex.Imports(f, readText(in.HeadDir, f)))
				before = toSet(codeindex.Imports(f, readText(in.BaseDir, f)))
			}
			for _, im := range imports {
				// The trailing slash lets `**/infra/**` match the package itself.
				if !config.MatchAny(b.DenyImports, im) && !config.MatchAny(b.DenyImports, im+"/") {
					continue
				}
				msg := fmt.Sprintf("%s imports %s", f, im)
				if b.Reason != "" {
					msg += " (" + b.Reason + ")"
				}
				if before[im] {
					existing = append(existing, msg)
				} else {
					added = append(added, msg)
				}
			}
		}
	}
	if len(existing) > 0 {
		rep.add(Warn, check, "existing violations: "+strings.Join(uniqueSorted(existing), "; "))
	}
	if len(added) > 0 {
		rep.add(Fail, check, strings.Join(uniqueSorted(added), "; "))
	} else if len(existing) == 0 {
		rep.add(Pass, check, fmt.Sprintf("%d import boundary(ies) hold", len(in.Standards.Boundaries)))
	}
}

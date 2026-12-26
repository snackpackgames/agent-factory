package codeindex

import (
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	pyFromRe   = regexp.MustCompile(`(?m)^\s*from\s+(\.*)([\w.]*)\s+import\s+([^#\n]*)`)
	pyImportRe = regexp.MustCompile(`(?m)^\s*import\s+([\w., ]+)`)
	jsImportRe = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(?\s*|\brequire\s*\(\s*)["']([^"'\n]+)["']`)
	dottedRe   = regexp.MustCompile(`(?m)^\s*(?:pub\s+|global\s+)?(?:import|using|use)\s+(?:static\s+)?([\w.:\\]+)`)
	quotedRe   = regexp.MustCompile(`(?m)(?:^\s*#\s*include\s*["<]|\brequire(?:_relative)?\s*\(?\s*["']|\bpreload\(\s*["'](?:res://)?)([^"'>\n]+)`)
)

// Imports lists what a source file imports as slash-separated paths, such as
// "app/infra/db". Relative imports are resolved against the file's own directory.
func Imports(p, src string) []string {
	dir := path.Dir(p)
	var out []string
	add := func(s string) {
		if s = strings.Trim(s, "/ "); s != "" && s != "." {
			out = append(out, s)
		}
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".go":
		// Import declarations parse even while the rest of the file is broken.
		f, _ := parser.ParseFile(token.NewFileSet(), p, src, parser.ImportsOnly)
		if f == nil {
			return nil
		}
		for _, im := range f.Imports {
			if s, err := strconv.Unquote(im.Path.Value); err == nil {
				add(s)
			}
		}
	case ".py":
		for _, m := range pyFromRe.FindAllStringSubmatch(src, -1) {
			mod := strings.ReplaceAll(m[2], ".", "/")
			if n := len(m[1]); n > 0 {
				mod = path.Join(dir, strings.Repeat("../", n-1), mod)
			}
			add(mod)
			for _, name := range strings.Split(strings.Trim(m[3], "() "), ",") {
				if f := strings.Fields(name); len(f) > 0 && f[0] != "*" {
					add(path.Join(mod, f[0]))
				}
			}
		}
		for _, m := range pyImportRe.FindAllStringSubmatch(src, -1) {
			for _, name := range strings.Split(m[1], ",") {
				if f := strings.Fields(name); len(f) > 0 {
					add(strings.ReplaceAll(f[0], ".", "/"))
				}
			}
		}
	case ".js", ".jsx", ".mjs", ".ts", ".tsx":
		for _, m := range jsImportRe.FindAllStringSubmatch(src, -1) {
			if strings.HasPrefix(m[1], ".") {
				add(path.Join(dir, m[1]))
			} else {
				add(m[1])
			}
		}
	case ".c", ".h", ".cc", ".cpp", ".hpp", ".rb", ".lua", ".gd":
		for _, m := range quotedRe.FindAllStringSubmatch(src, -1) {
			if strings.HasPrefix(m[1], ".") {
				add(path.Join(dir, m[1]))
			} else {
				add(m[1])
			}
		}
	default:
		for _, m := range dottedRe.FindAllStringSubmatch(src, -1) {
			add(strings.NewReplacer("::", "/", ".", "/", `\`, "/").Replace(m[1]))
		}
	}
	return out
}

package codeindex

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const original = `package a

// SumPositive adds up the positive entries.
func SumPositive(values []int, limit int) (int, error) {
	total := 0
	for i, v := range values {
		if i >= limit {
			return 0, fmt.Errorf("too many values: %d", len(values))
		}
		if v > 0 {
			total += v
		}
	}
	return total, nil
}
`

const unrelated = `package a

func OpenLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}
`

func build(t *testing.T, cache string, files map[string]string) *Index {
	t.Helper()
	dir := t.TempDir()
	var names []string
	for name, src := range files {
		names = append(names, name)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := Build(dir, names, cache)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestNearestSeparatesCopiesFromUnrelatedCode(t *testing.T) {
	renamed := strings.NewReplacer("SumPositive", "AddPositive", "total", "sum", "values", "items").Replace(original)
	ix := build(t, "", map[string]string{"a.go": original, "b.go": renamed, "c.go": unrelated})
	if len(ix.Chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(ix.Chunks))
	}
	if j, s := ix.Nearest(0, 1); ix.Chunks[j].Path != "b.go" || s < 0.6 {
		t.Errorf("renamed copy: nearest=%s score=%.2f", ix.Chunks[j].Path, s)
	}
	if _, s := ix.Nearest(2, 1); s > 0.5 {
		t.Errorf("unrelated code scored %.2f", s)
	}
	exact := build(t, "", map[string]string{"a.go": original, "b.go": original})
	if _, s := exact.Nearest(0, 1); s < 0.999 {
		t.Errorf("exact copy scored %.3f, want 1", s)
	}
	if j, _ := exact.Nearest(0, 1000); j != -1 {
		t.Errorf("chunks below minTokens must be ignored, got %d", j)
	}
}

func TestHashIgnoresCommentsAndWhitespace(t *testing.T) {
	a := chunkSource("a.go", original)[0]
	b := chunkSource("b.go", strings.ReplaceAll(original, "\t\tif v > 0 {", "\t\t// keep positives\n\t\t  if v > 0 {"))[0]
	if a.Hash != b.Hash {
		t.Error("formatting and comments changed the content hash")
	}
}

func TestSearchFindsCodeByDescription(t *testing.T) {
	ix := build(t, "", map[string]string{"a.go": original, "c.go": unrelated})
	if got := ix.Search("sum of positive values", 1); len(got) != 1 || got[0].Chunk.Path != "a.go" {
		t.Errorf("unexpected matches: %+v", got)
	}
	if got := ix.Search("zebra", 5); len(got) != 0 {
		t.Errorf("expected no matches, got %+v", got)
	}
}

func TestDeclarationsAcrossLanguages(t *testing.T) {
	decls := []string{
		"func (c *Client) Get(id string) error {",
		"def load(path):",
		"    async def fetch(self):",
		"pub(crate) fn parse(input: &str) -> Result<()> {",
		"export async function run(args) {",
		"export const add = (a, b) => {",
		"    public static List<int> Sort(List<int> xs)",
		"  render(props) {",
		"static int count(const char *s) {",
		"fun main() {",
	}
	for _, d := range decls {
		if !isDecl(d) {
			t.Errorf("not recognized as a declaration: %q", d)
		}
	}
	for _, d := range []string{"\tif (x) {", "import (", "\treturn foo(bar)", "x = call(y);", "  while (true) {", "}"} {
		if isDecl(d) {
			t.Errorf("wrongly recognized as a declaration: %q", d)
		}
	}
}

func TestPathClassification(t *testing.T) {
	for _, p := range []string{"a/b_test.go", "tests/x.py", "src/a.test.ts", "test_x.py", "src/FooTests.cs", "x/__tests__/a.js"} {
		if !IsTest(p) {
			t.Errorf("%s should be a test", p)
		}
	}
	for _, p := range []string{"a/latest.go", "src/contest.py", "a/protest/x.go", "attestation.ts"} {
		if IsTest(p) {
			t.Errorf("%s should not be a test", p)
		}
	}
	if IsSource("README.md") || !IsSource("a/B.CS") {
		t.Error("IsSource misclassified a path")
	}
}

func TestSubwords(t *testing.T) {
	for id, want := range map[string][]string{
		"parseHTTPServer": {"parse", "http", "server"},
		"snake_case_ids":  {"snake", "case", "ids"},
		"ListTriggers":    {"list", "trigger"},
		"userID":          {"user", "id"},
		"class":           {"class"},
	} {
		if got := subwords(id); !reflect.DeepEqual(got, want) {
			t.Errorf("subwords(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestCacheRoundTripAndRecovery(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache", "index.gob")
	files := map[string]string{"a.go": original, "c.go": unrelated}
	first := build(t, cache, files)
	cached := readCache(cache)
	if len(cached.Files) != 2 {
		t.Fatalf("cache holds %d files, want 2", len(cached.Files))
	}
	if second := build(t, cache, files); !reflect.DeepEqual(first.Chunks, second.Chunks) {
		t.Error("cached chunks differ from fresh ones")
	}
	// A changed file must not be served from the cache.
	files["a.go"] = unrelated
	if ix := build(t, cache, files); strings.Contains(ix.Chunks[0].Decl, "SumPositive") {
		t.Error("stale chunk served from cache")
	}
	if err := os.WriteFile(cache, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ix := build(t, cache, files); len(ix.Chunks) != 2 {
		t.Errorf("corrupt cache not rebuilt: %d chunks", len(ix.Chunks))
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(cache), ".gitignore")); err != nil || string(b) != "*\n" {
		t.Errorf("cache directory does not ignore itself: %q %v", b, err)
	}
}

func FuzzChunkSource(f *testing.F) {
	f.Add(original)
	f.Add("def a():\n  '''\n\"unterminated")
	f.Fuzz(func(t *testing.T, src string) {
		for _, c := range chunkSource("a.py", src) {
			if c.Line < 1 || c.Line > strings.Count(src, "\n")+1 {
				t.Fatalf("line %d out of range", c.Line)
			}
		}
	})
}

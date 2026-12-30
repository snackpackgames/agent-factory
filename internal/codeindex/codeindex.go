// Package codeindex is a small local vector index over a repository's source code.
// It splits files into declaration-sized chunks, embeds each chunk as sparse hashed
// feature vectors, and answers two questions offline: "is this new code a near copy
// of existing code?" and "does something like this already exist?".
//
// Embeddings are lexical and structural, not neural: renamed or lightly edited copies
// score high, but an independent rewrite of the same behavior may not be found.
package codeindex

import (
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"hash/fnv"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// cacheVersion must change whenever chunking or embedding changes.
const cacheVersion = 1

const maxFileBytes = 1 << 20

var sourceExts = map[string]bool{
	".go": true, ".py": true, ".rb": true, ".rs": true, ".java": true, ".kt": true, ".swift": true,
	".cs": true, ".c": true, ".h": true, ".cc": true, ".cpp": true, ".hpp": true, ".php": true,
	".js": true, ".jsx": true, ".mjs": true, ".ts": true, ".tsx": true, ".gd": true, ".lua": true, ".sh": true,
}

var testPathRe = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|spec|testdata)/|_test\.\w+$|(^|/)test_[^/]*$|\.(test|spec)\.\w+$|Tests?\.(cs|java|kt|swift)$`)

// IsSource reports whether a slash-separated path is a supported source language.
func IsSource(p string) bool { return sourceExts[strings.ToLower(path.Ext(p))] }

// IsTest reports whether a slash-separated path follows a common test-file convention.
func IsTest(p string) bool { return testPathRe.MatchString(p) }

type feature struct {
	H uint32
	W float32
}

// Chunk is one declaration-sized region of a file and its embeddings.
type Chunk struct {
	Path   string
	Line   int
	Decl   string // trimmed declaration line
	Hash   string // content hash ignoring whitespace and comments
	Tokens int

	Struct []feature // token trigrams with identifiers and literals normalized
	Lex    []feature // identifier subwords
	Words  []feature // search terms: declaration, doc comment, path, body
}

// Match is a chunk and its similarity to a query, in [0, 1].
type Match struct {
	Chunk Chunk
	Score float64
}

var (
	declRes = []*regexp.Regexp{
		regexp.MustCompile(`^\s*(?:(?:export|default|pub(?:\([^)]*\))?|public|private|protected|internal|static|async|abstract|override|final|open|suspend|inline|virtual|unsafe|const)\s+)*(?:func|function|def|fn|fun|class|struct|trait|impl)\b`),
		regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|static|async|abstract|override|final|virtual)\s+)+[\w<>\[\],.?\s]*\(`),
		regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var)\s+\w+\s*=\s*(?:async\s*)?(?:function\b|\([^)]*\)\s*(?::[^=]+)?=>|\w+\s*=>)`),
		regexp.MustCompile(`^[A-Za-z_][\w\s*&<>:,]*\([^;]*$`),
		regexp.MustCompile(`^\s+(?:async\s+)?\w+\([^)]*\)\s*(?::\s*[\w<>\[\]| ]+)?\s*\{\s*$`),
	}
	controlRe = regexp.MustCompile(`^\s*(?:if|for|while|switch|catch|return|else|elif|foreach|using|lock|with|match|defer|go|select|case)\b|^\s*(?:import|var|const|type)\s*\(`)
	tokenRe   = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|'(?:[^'\\\\]|\\\\.)*'|`[^`]*`|[A-Za-z_]\\w*|\\d[\\w.]*|[^\\s\\w]")
	blockRe   = regexp.MustCompile(`(?m)^\s*(?://|#|\*|/\*|--\s).*$|\s//\s.*$`)
	wordRe    = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]*`)
)

var keywords = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`if else elif for while do switch case default break continue return
		func function def fn fun class struct trait impl interface enum type var let const new delete
		try catch except finally throw raise defer go select range in is not and or nil null None true false
		True False async await yield lambda import from package using namespace public private protected static
		self this super match map make append len`) {
		m[k] = true
	}
	return m
}()

func isDecl(line string) bool {
	if controlRe.MatchString(line) {
		return false
	}
	for _, re := range declRes {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

func isComment(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*")
}

// chunkSource splits source text at declaration lines. Text before the first
// declaration (imports, constants) is not indexed.
func chunkSource(p, src string) []Chunk {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var starts []int
	for i, l := range lines {
		if isDecl(l) {
			starts = append(starts, i)
		}
	}
	var out []Chunk
	for n, s := range starts {
		end := len(lines)
		if n+1 < len(starts) {
			end = starts[n+1]
		}
		doc := s
		for doc > 0 && isComment(lines[doc-1]) {
			doc--
		}
		out = append(out, embed(p, s+1, lines[s], strings.Join(lines[doc:s], "\n"), strings.Join(lines[s:end], "\n")))
	}
	return out
}

func embed(p string, line int, decl, doc, body string) Chunk {
	toks := tokenRe.FindAllString(blockRe.ReplaceAllString(body, ""), -1)
	norm := make([]string, len(toks))
	lex := map[string]float64{}
	for i, t := range toks {
		c := t[0]
		switch {
		case c == '"' || c == '\'' || c == '`':
			norm[i] = "S"
			lex[t]++
		case c >= '0' && c <= '9':
			norm[i] = "N"
		case keywords[t]:
			norm[i] = t
		case c == '_' || unicode.IsLetter(rune(c)):
			norm[i] = "I"
			for _, w := range subwords(t) {
				lex[w]++
			}
		default:
			norm[i] = t
		}
	}
	grams := map[string]float64{}
	for i := 0; i+2 < len(norm); i++ {
		grams[norm[i]+" "+norm[i+1]+" "+norm[i+2]]++
	}
	words := map[string]float64{}
	addWords(words, decl, 3)
	addWords(words, doc, 3)
	addWords(words, p, 1)
	addWords(words, body, 1)

	sum := sha256.Sum256([]byte(strings.Join(toks, " ")))
	return Chunk{
		Path: p, Line: line, Decl: strings.TrimSpace(decl),
		Hash: hex.EncodeToString(sum[:]), Tokens: len(toks),
		Struct: vector(grams), Lex: vector(lex), Words: vector(words),
	}
}

func addWords(dst map[string]float64, text string, weight float64) {
	for _, id := range wordRe.FindAllString(text, -1) {
		if keywords[id] {
			continue
		}
		for _, w := range subwords(id) {
			if len(w) > 1 {
				dst[w] += weight
			}
		}
	}
}

// subwords splits an identifier on underscores and camelCase, lowercased, dropping a plural "s".
func subwords(id string) []string {
	var out []string
	rs := []rune(id)
	start := 0
	flush := func(end int) {
		if w := strings.ToLower(strings.Trim(string(rs[start:end]), "_")); w != "" {
			if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
				w = w[:len(w)-1]
			}
			out = append(out, w)
		}
		start = end
	}
	for i := 1; i < len(rs); i++ {
		camel := unicode.IsUpper(rs[i]) && (!unicode.IsUpper(rs[i-1]) || (i+1 < len(rs) && unicode.IsLower(rs[i+1])))
		if rs[i] == '_' || camel {
			flush(i)
		}
	}
	flush(len(rs))
	return out
}

func vector(counts map[string]float64) []feature {
	acc := map[uint32]float64{}
	for k, n := range counts {
		h := fnv.New32a()
		_, _ = h.Write([]byte(k))
		acc[h.Sum32()] += 1 + math.Log(n)
	}
	out := make([]feature, 0, len(acc))
	for h, w := range acc {
		out = append(out, feature{h, float32(w)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].H < out[j].H })
	return out
}

// Index is an in-memory set of embedded chunks.
type Index struct {
	Chunks                       []Chunk
	dfStruct, dfLex, dfWords     map[uint32]int
	normStruct, normLex, normWrd []float64
}

type cachedFile struct {
	Sum    [32]byte
	Chunks []Chunk
}

type cacheData struct {
	Version int
	Files   map[string]cachedFile
}

// Build indexes the given slash-separated files under root. When cachePath is set,
// embeddings of unchanged files are reused from it and it is rewritten afterwards.
// Never pass a cachePath a pull request could have written when enforcing checks.
func Build(root string, files []string, cachePath string) (*Index, error) {
	old := cacheData{}
	if cachePath != "" {
		old = readCache(cachePath)
	}
	next := cacheData{Version: cacheVersion, Files: map[string]cachedFile{}}
	ix := &Index{dfStruct: map[uint32]int{}, dfLex: map[uint32]int{}, dfWords: map[uint32]int{}}
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	for i, f := range sorted {
		if i > 0 && f == sorted[i-1] {
			continue // git lists a conflicted file once per merge stage
		}
		full := filepath.Join(root, filepath.FromSlash(f))
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileBytes {
			continue // deleted, symlinked, or implausibly large (generated) files
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		cf, ok := old.Files[f]
		if sum := sha256.Sum256(raw); !ok || cf.Sum != sum {
			cf = cachedFile{Sum: sum, Chunks: chunkSource(f, string(raw))}
		}
		next.Files[f] = cf
		ix.Chunks = append(ix.Chunks, cf.Chunks...)
	}
	for _, c := range ix.Chunks {
		count(ix.dfStruct, c.Struct)
		count(ix.dfLex, c.Lex)
		count(ix.dfWords, c.Words)
	}
	for _, c := range ix.Chunks {
		ix.normStruct = append(ix.normStruct, ix.norm(ix.dfStruct, c.Struct))
		ix.normLex = append(ix.normLex, ix.norm(ix.dfLex, c.Lex))
		ix.normWrd = append(ix.normWrd, ix.norm(ix.dfWords, c.Words))
	}
	if cachePath != "" {
		if err := writeCache(cachePath, next); err != nil {
			return nil, err
		}
	}
	return ix, nil
}

func count(df map[uint32]int, v []feature) {
	for _, f := range v {
		df[f.H]++
	}
}

func (ix *Index) idf(df map[uint32]int, h uint32) float64 {
	return math.Log(1 + float64(len(ix.Chunks)+1)/float64(df[h]+1))
}

func (ix *Index) norm(df map[uint32]int, v []feature) float64 {
	var s float64
	for _, f := range v {
		w := float64(f.W) * ix.idf(df, f.H)
		s += w * w
	}
	return math.Sqrt(s)
}

func (ix *Index) cosine(df map[uint32]int, a, b []feature, na, nb float64) float64 {
	if na == 0 || nb == 0 {
		return 0
	}
	var dot float64
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i].H < b[j].H:
			i++
		case a[i].H > b[j].H:
			j++
		default:
			w := ix.idf(df, a[i].H)
			dot += float64(a[i].W) * float64(b[j].W) * w * w
			i++
			j++
		}
	}
	return dot / (na * nb)
}

func (ix *Index) similarity(i, j int) float64 {
	a, b := ix.Chunks[i], ix.Chunks[j]
	return 0.5*ix.cosine(ix.dfStruct, a.Struct, b.Struct, ix.normStruct[i], ix.normStruct[j]) +
		0.5*ix.cosine(ix.dfLex, a.Lex, b.Lex, ix.normLex[i], ix.normLex[j])
}

// Nearest returns the most similar other chunk of at least minTokens tokens.
func (ix *Index) Nearest(i, minTokens int) (match int, score float64) {
	match = -1
	for j := range ix.Chunks {
		if j == i || ix.Chunks[j].Tokens < minTokens {
			continue
		}
		if s := ix.similarity(i, j); s > score {
			match, score = j, s
		}
	}
	return match, score
}

// Search ranks chunks by similarity to a natural-language or identifier query.
func (ix *Index) Search(query string, limit int) []Match {
	words := map[string]float64{}
	addWords(words, query, 1)
	q := vector(words)
	nq := ix.norm(ix.dfWords, q)
	var out []Match
	for i, c := range ix.Chunks {
		if s := ix.cosine(ix.dfWords, q, c.Words, nq, ix.normWrd[i]); s > 0 {
			out = append(out, Match{c, s})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// readCache returns an empty cache when the file is missing, corrupt, or from another version.
func readCache(p string) cacheData {
	f, err := os.Open(p)
	if err != nil {
		return cacheData{}
	}
	defer f.Close()
	var c cacheData
	if err := gob.NewDecoder(f).Decode(&c); err != nil || c.Version != cacheVersion {
		return cacheData{}
	}
	return c
}

// EnsureCacheDir creates a directory that git ignores without any .gitignore change.
func EnsureCacheDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o644)
}

func writeCache(p string, c cacheData) error {
	dir := filepath.Dir(p)
	if err := EnsureCacheDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "index-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := gob.NewEncoder(tmp).Encode(c); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

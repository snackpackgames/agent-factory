package config

import "testing"

func FuzzRunsPerDay(f *testing.F) {
	for _, seed := range []string{
		"0 2 * * *",
		"*/15 * * * *",
		"0,30 9-17 * * 1-5",
		"5/20 */6 * * *",
		"60 * * * *",
		"* 24 * * *",
		"*/0 * * * *",
		"",
		"* * * *",
		"a b c d e",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		n, err := RunsPerDay(expr)
		if err == nil && (n < 1 || n > 1440) {
			t.Fatalf("RunsPerDay(%q) = %d, out of valid range [1, 1440]", expr, n)
		}
	})
}

func FuzzCompileGlob(f *testing.F) {
	for _, seed := range []string{
		".agent-factory/**",
		"**/*_test.go",
		"*.md",
		"./verify/**",
		"a+b(c)[d].txt",
		"file?.txt",
		"",
		"***",
	} {
		f.Add(seed, "src/file1.txt")
	}
	f.Fuzz(func(t *testing.T, pattern, sample string) {
		re, err := CompileGlob(pattern)
		if err != nil {
			return
		}
		_ = re.MatchString(sample)
	})
}

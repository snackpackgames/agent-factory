package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestMutantsFlipOnlySelectedLines(t *testing.T) {
	src := "package p\n\nfunc f(a, b int) bool {\n\tif a < b {\n\t\treturn true\n\t}\n\treturn a == b\n}\n"
	ms, err := mutants("p.go", []byte(src), func(l int) bool { return l != 7 })
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range ms {
		got = append(got, m.from+" -> "+m.to)
	}
	if want := []string{"< -> <=", "true -> false"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if want := strings.Replace(src, "a < b", "a <= b", 1); string(ms[0].src) != want {
		t.Errorf("mutated source:\n%s", ms[0].src)
	}
}

func TestChangedLines(t *testing.T) {
	got := changedLines("@@ -1 +2 @@\n+x\n@@ -5,2 +9,2 @@ func f\n+y\n+z\n@@ -20,3 +30,0 @@\n-gone\n")
	if want := map[int]bool{2: true, 9: true, 10: true}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestSampleSpreadsEvenly(t *testing.T) {
	var all []mutant
	for i := 1; i <= 10; i++ {
		all = append(all, mutant{line: i})
	}
	got := sample(all, 2)
	if len(got) != 2 || got[0].line != 1 || got[1].line != 6 {
		t.Errorf("got %+v", got)
	}
	if len(sample(all, 10)) != 10 {
		t.Error("a sample at the limit must keep everything")
	}
}

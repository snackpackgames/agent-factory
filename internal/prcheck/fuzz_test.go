package prcheck

import (
	"strings"
	"testing"

	"github.com/snackpackgames/agent-factory/internal/config"
)

func FuzzParseResultBlock(f *testing.F) {
	f.Add("")
	f.Add("ordinary PR body with no marker")
	f.Add(config.ResultBlockMarker + "\n{}\n-->")
	f.Add(config.ResultBlockMarker + "\n{not json\n-->")
	f.Add(config.ResultBlockMarker + "\n{}")
	f.Add(config.ResultBlockMarker + "\n{\"automation\":\"a/b\",\"model\":\"m\",\"done_when\":[],\"verify\":[],\"artifacts\":{}}\n-->")

	f.Fuzz(func(t *testing.T, body string) {
		res, found, err := ParseResultBlock(body)
		hasMarker := strings.Contains(body, config.ResultBlockMarker)
		if found != hasMarker {
			t.Fatalf("found=%v disagrees with marker presence=%v", found, hasMarker)
		}
		if err == nil && found && res == nil {
			t.Fatalf("found=true and err=nil but res=nil")
		}
	})
}

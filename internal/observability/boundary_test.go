package observability

import (
	"os/exec"
	"strings"
	"testing"
)

// The CLI is built from source by action.yml, so it must stay free of
// dashboard-only packages.
func TestCLINeverImportsDashboard(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/snackpackgames/agent-factory/cmd/agent-factory").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if len(deps) == 0 {
		t.Fatal("go list returned no dependencies")
	}
	for _, d := range deps {
		if strings.Contains(d+"/", "/internal/dashboard/") {
			t.Errorf("cmd/agent-factory must not import %s", d)
		}
	}
}

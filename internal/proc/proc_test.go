package proc

import "testing"

func TestCommandRuns(t *testing.T) {
	cmd := Command("go", "version")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		t.Fatalf("go version: %v %q", err, out)
	}
}

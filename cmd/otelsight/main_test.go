package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMainVersion runs main in a child process (it calls os.Exit).
func TestMainVersion(t *testing.T) {
	if os.Getenv("OTELSIGHT_MAIN_CHILD") == "1" {
		os.Args = []string{"otelsight", "version"}
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainVersion$")
	cmd.Env = append(os.Environ(), "OTELSIGHT_MAIN_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "collector v0.166.0") {
		t.Fatalf("main: %v\n%s", err, out)
	}
}

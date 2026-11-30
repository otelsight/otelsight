package e2e

import (
	"bufio"
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestRecord runs the real binary on 127.0.0.1:0, learns the ports from its
// log, waits for GET /health (no sleeps), sends OTLP/HTTP JSON, stops it
// with POST /stop and checks the fixture and volume file.
func TestRecord(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(bin, "record", "--grpc", "", "--http", "127.0.0.1:0", "--admin", "127.0.0.1:0",
		"--max-records", "0", "--duration", "1m", "--out-dir", dir)
	cmd.Env = os.Environ()
	if d := os.Getenv("OTELSIGHT_E2E_COVERDIR"); d != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+d)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	addrs := map[string]string{}
	sc := bufio.NewScanner(stderr)
	re := regexp.MustCompile(`^info: (OTLP/HTTP|admin) .*on (127\.0\.0\.1:\d+)$`)
	for len(addrs) < 2 && sc.Scan() {
		if m := re.FindStringSubmatch(sc.Text()); m != nil {
			addrs[m[1]] = m[2]
		}
	}
	go func() {
		for sc.Scan() { // drain the rest of the log
		}
	}()
	admin := "http://" + addrs["admin"]
	resp, err := http.Get(admin + "/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("health: %v %v", resp, err)
	}
	_ = resp.Body.Close()
	body := `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"logRecords":[{"timeUnixNano":"1","body":{"stringValue":"paid by 10.1.2.3"}},{"timeUnixNano":"2","body":{"stringValue":"shipped"}}]}]}]}`
	resp, err = http.Post("http://"+addrs["OTLP/HTTP"]+"/v1/logs", "application/json", strings.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("export: %v %v", resp, err)
	}
	_ = resp.Body.Close()
	resp, err = http.Post(admin+"/stop", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("record: %v\n%s", err, stdout.String())
		}
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("record did not stop after POST /stop")
	}
	if !strings.Contains(stdout.String(), "logs     received 2 records") {
		t.Errorf("summary:\n%s", stdout.String())
	}
	fx := read(t, filepath.Join(dir, "recorded.logs.otlp.json"))
	if strings.Contains(fx, "10.1.2.3") || !strings.Contains(fx, "shipped") {
		t.Errorf("fixture:\n%s", fx)
	}
	if v := read(t, filepath.Join(dir, "recorded.logs.otlp.json.volume.json")); !strings.Contains(v, `"records_received": 2`) {
		t.Errorf("volume:\n%s", v)
	}
	// The recording is a fixture as is.
	cfg := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfg, []byte("service:\n  pipelines:\n    logs: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	otelsight(t, dir, "diff", "--base-config", cfg, "--config", cfg, "--fixtures", "*.otlp.json", "--cost-per-gb", "0.3", "--format", "markdown").
		want(t, 0, "the traffic volume otelsight record measured")
}

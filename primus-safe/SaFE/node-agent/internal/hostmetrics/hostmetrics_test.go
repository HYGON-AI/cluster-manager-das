package hostmetrics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGather(t *testing.T) {
	dir := t.TempDir()
	stat := filepath.Join(dir, "stat")
	mem := filepath.Join(dir, "meminfo")
	if err := os.WriteFile(stat, []byte("cpu  10 2 3 40 5 6 7 8 99 100\ncpu0 1 1 1 1 1 1 1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mem, []byte("MemTotal: 1024 kB\nMemAvailable: 256 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload, err := New(stat, mem).Gather()
	if err != nil {
		t.Fatal(err)
	}
	body := string(payload)
	for _, expected := range []string{
		`primus_node_host_cpu_ticks_total{mode="steal"} 8`,
		`primus_node_host_memory_bytes{state="total"} 1048576`,
		`primus_node_host_memory_bytes{state="available"} 262144`,
		`primus_node_host_metrics_scrape_success 1`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("missing %q in %s", expected, body)
		}
	}
	if strings.Contains(body, "99") {
		t.Fatalf("guest values must not be exported: %s", body)
	}
}

func TestGatherFailsWithoutMemAvailable(t *testing.T) {
	dir := t.TempDir()
	stat := filepath.Join(dir, "stat")
	mem := filepath.Join(dir, "meminfo")
	_ = os.WriteFile(stat, []byte("cpu 1 2 3 4 5 6 7 8\n"), 0o600)
	_ = os.WriteFile(mem, []byte("MemTotal: 1024 kB\n"), 0o600)
	if _, err := New(stat, mem).Gather(); err == nil {
		t.Fatal("expected missing MemAvailable error")
	}
}

func TestGatherAcceptsZeroMemAvailable(t *testing.T) {
	dir := t.TempDir()
	stat := filepath.Join(dir, "stat")
	mem := filepath.Join(dir, "meminfo")
	_ = os.WriteFile(stat, []byte("cpu 1 2 3 4 5 6 7 8\n"), 0o600)
	_ = os.WriteFile(mem, []byte("MemTotal: 1024 kB\nMemAvailable: 0 kB\n"), 0o600)
	payload, err := New(stat, mem).Gather()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `primus_node_host_memory_bytes{state="available"} 0`) {
		t.Fatalf("zero available memory was not exported: %s", payload)
	}
}

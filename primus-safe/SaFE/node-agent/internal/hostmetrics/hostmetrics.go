package hostmetrics

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const maxProcBytes = 1 << 20

type Source struct {
	statPath string
	memPath  string
}

func New(statPath, memPath string) *Source {
	return &Source{statPath: statPath, memPath: memPath}
}

func (s *Source) Name() string { return "host" }

func (s *Source) Gather() ([]byte, error) {
	ticks, err := readCPUTicks(s.statPath)
	if err != nil {
		return nil, err
	}
	memory, err := readMemory(s.memPath)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString("# TYPE primus_node_host_cpu_ticks_total counter\n")
	for _, mode := range []string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal"} {
		fmt.Fprintf(&out, "primus_node_host_cpu_ticks_total{mode=%q} %d\n", mode, ticks[mode])
	}
	out.WriteString("# TYPE primus_node_host_memory_bytes gauge\n")
	for _, state := range []string{"total", "available"} {
		fmt.Fprintf(&out, "primus_node_host_memory_bytes{state=%q} %d\n", state, memory[state])
	}
	out.WriteString("# TYPE primus_node_host_metrics_scrape_success gauge\n")
	out.WriteString("primus_node_host_metrics_scrape_success 1\n")
	return out.Bytes(), nil
}

func readBounded(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxProcBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProcBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, maxProcBytes)
	}
	return data, nil
}

func readCPUTicks(path string) (map[string]uint64, error) {
	data, err := readBounded(path)
	if err != nil {
		return nil, fmt.Errorf("read host cpu statistics: %w", err)
	}
	var fields []string
	for _, line := range strings.Split(string(data), "\n") {
		candidate := strings.Fields(line)
		if len(candidate) > 0 && candidate[0] == "cpu" {
			fields = candidate
			break
		}
	}
	if len(fields) < 9 {
		return nil, fmt.Errorf("aggregate cpu line has %d fields", len(fields))
	}
	modes := []string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal"}
	result := make(map[string]uint64, len(modes))
	for index, mode := range modes {
		value, parseErr := strconv.ParseUint(fields[index+1], 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("parse cpu %s: %w", mode, parseErr)
		}
		result[mode] = value
	}
	return result, nil
}

func readMemory(path string) (map[string]uint64, error) {
	data, err := readBounded(path)
	if err != nil {
		return nil, fmt.Errorf("read host memory statistics: %w", err)
	}
	wanted := map[string]string{"MemTotal": "total", "MemAvailable": "available"}
	result := make(map[string]uint64, len(wanted))
	found := make(map[string]bool, len(wanted))
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		state, ok := wanted[key]
		if !ok {
			continue
		}
		value, parseErr := strconv.ParseUint(fields[1], 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s: %w", key, parseErr)
		}
		if len(fields) >= 3 && fields[2] != "kB" {
			return nil, fmt.Errorf("unsupported %s unit %q", key, fields[2])
		}
		result[state] = value * 1024
		found[state] = true
	}
	if !found["total"] || !found["available"] || result["total"] == 0 {
		return nil, fmt.Errorf("MemTotal or MemAvailable is missing")
	}
	return result, nil
}

package config

import "testing"

func TestParserWorkersThresholds(t *testing.T) {
	cfg := Config{MaxWorkers: 4}
	for pods, want := range map[int]int{0: 1, 99: 1, 100: 2, 4095: 2, 4096: 4, 10000: 4} {
		if got := cfg.ParserWorkers(pods); got != want {
			t.Fatalf("pods=%d workers=%d want=%d", pods, got, want)
		}
	}
}

package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	RobustEndpoint       string
	IndexPrefix          string
	ParserCommand        string
	HealthAddress        string
	PollInterval         time.Duration
	HangThreshold        time.Duration
	DrainSilence         time.Duration
	EpisodeAdjacency     time.Duration
	ScrollTTL            time.Duration
	PageSize             int
	MaxDocumentBytes     int
	MaxResponseBytes     int64
	MaxInFlightPageBytes int64
	PodsPerShard         int
	MaxPodIncarnations   int
	MaxSubmitterAttempts int
	MaxWorkers           int
	ReconcileTimeout     time.Duration
	Retention            time.Duration
	Timezone             string
}

func Load() (Config, error) {
	c := Config{
		RobustEndpoint:       env("ROBUST_ANALYZER_ENDPOINT", "http://robust-analyzer.primus-robust.svc:8085"),
		IndexPrefix:          env("LOG_INDEX_PREFIX", "node-"),
		ParserCommand:        env("PARSER_COMMAND", "python3 /app/parser/worker.py"),
		HealthAddress:        env("HEALTH_ADDRESS", ":8080"),
		PollInterval:         seconds("POLL_INTERVAL_SECONDS", 10),
		HangThreshold:        seconds("HANG_THRESHOLD_SECONDS", 1200),
		DrainSilence:         seconds("DRAIN_SILENCE_SECONDS", 300),
		EpisodeAdjacency:     seconds("EPISODE_ADJACENCY_SECONDS", 300),
		ScrollTTL:            seconds("SCROLL_TTL_SECONDS", 120),
		PageSize:             integer("PAGE_SIZE", 500),
		MaxDocumentBytes:     integer("MAX_DOCUMENT_BYTES", 1024*1024),
		MaxResponseBytes:     int64(integer("MAX_RESPONSE_BYTES", 16*1024*1024)),
		MaxInFlightPageBytes: int64(integer("MAX_INFLIGHT_PAGE_BYTES", 256*1024*1024)),
		PodsPerShard:         integer("PODS_PER_SHARD", 200),
		MaxPodIncarnations:   integer("MAX_POD_INCARNATIONS", 20000),
		MaxSubmitterAttempts: integer("MAX_SUBMITTER_ATTEMPTS", 50),
		MaxWorkers:           integer("MAX_WORKERS", 4),
		ReconcileTimeout:     seconds("RECONCILE_TIMEOUT_SECONDS", 180),
		Retention:            seconds("RETENTION_SECONDS", 30*24*60*60),
		Timezone:             env("DISPLAY_TIMEZONE", "Asia/Shanghai"),
	}
	if c.HangThreshold <= 0 || c.DrainSilence <= 0 || c.PollInterval <= 0 || c.EpisodeAdjacency <= 0 {
		return Config{}, fmt.Errorf("time thresholds must be positive")
	}
	if c.PageSize < 1 || c.PageSize > 5000 {
		return Config{}, fmt.Errorf("PAGE_SIZE must be in [1,5000]")
	}
	if c.MaxDocumentBytes < 1024 || int64(c.MaxDocumentBytes) > c.MaxResponseBytes {
		return Config{}, fmt.Errorf("MAX_DOCUMENT_BYTES must be in [1024, MAX_RESPONSE_BYTES]")
	}
	if c.PodsPerShard < 50 || c.PodsPerShard > 500 {
		return Config{}, fmt.Errorf("PODS_PER_SHARD must be in [50,500]")
	}
	if c.MaxPodIncarnations < c.PodsPerShard || c.MaxPodIncarnations > 100000 {
		return Config{}, fmt.Errorf("MAX_POD_INCARNATIONS is invalid")
	}
	if c.MaxSubmitterAttempts < 1 || c.MaxSubmitterAttempts > 1000 {
		return Config{}, fmt.Errorf("MAX_SUBMITTER_ATTEMPTS must be in [1,1000]")
	}
	if c.MaxWorkers < 1 || c.MaxWorkers > 4 {
		return Config{}, fmt.Errorf("MAX_WORKERS must be in [1,4]")
	}
	if c.ReconcileTimeout <= c.ScrollTTL {
		return Config{}, fmt.Errorf("RECONCILE_TIMEOUT_SECONDS must exceed SCROLL_TTL_SECONDS")
	}
	c.RobustEndpoint = strings.TrimRight(c.RobustEndpoint, "/")
	return c, nil
}

func (c Config) ParserWorkers(expectedPods int) int {
	want := 1
	if expectedPods >= 4096 {
		want = 4
	} else if expectedPods >= 100 {
		want = 2
	}
	if want > c.MaxWorkers {
		return c.MaxWorkers
	}
	return want
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func seconds(key string, fallback int) time.Duration {
	return time.Duration(integer(key, fallback)) * time.Second
}

func integer(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return n
}

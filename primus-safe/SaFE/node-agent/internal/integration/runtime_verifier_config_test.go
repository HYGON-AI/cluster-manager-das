package integration

import (
	"testing"

	"k8s.io/client-go/rest"
)

func TestConfigureRuntimeVerifierRateLimitIsBoundedForMonitorStartup(t *testing.T) {
	config := &rest.Config{QPS: 5, Burst: 10}
	configureRuntimeVerifierRateLimit(config)
	if config.QPS != runtimeVerifierQPS || config.Burst != runtimeVerifierBurst {
		t.Fatalf("unexpected verifier rate limit: QPS=%v Burst=%d", config.QPS, config.Burst)
	}
	if config.QPS <= 0 || config.QPS > 100 || config.Burst <= 0 || config.Burst > 200 {
		t.Fatalf("verifier rate limit is not bounded: QPS=%v Burst=%d", config.QPS, config.Burst)
	}
}

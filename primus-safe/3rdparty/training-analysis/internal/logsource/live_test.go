package logsource

import (
	"context"
	"os"
	"testing"
	"time"

	"training-analysis/internal/model"
)

// TestLiveRobustAnalyzer is opt-in and contains no cluster-specific defaults.
// It validates the existing Robust Analyzer raw/scroll contract without
// installing the Addon or creating a PyTorchJob.
func TestLiveRobustAnalyzer(t *testing.T) {
	endpoint := os.Getenv("ROBUST_ANALYZER_LIVE_ENDPOINT")
	if endpoint == "" {
		t.Skip("ROBUST_ANALYZER_LIVE_ENDPOINT is not set")
	}
	since, err := time.Parse(time.RFC3339, os.Getenv("LIVE_SINCE"))
	if err != nil {
		t.Fatal(err)
	}
	identity := model.WorkloadIdentity{
		WorkloadID: os.Getenv("LIVE_WORKLOAD_ID"), Dispatch: os.Getenv("LIVE_DISPATCH"), DispatchStart: since,
		Pods: []model.PodIdentity{{Name: os.Getenv("LIVE_POD"), UID: os.Getenv("LIVE_POD_UID"), Role: os.Getenv("LIVE_ROLE"), ContainerName: os.Getenv("LIVE_CONTAINER"), ContainerID: os.Getenv("LIVE_CONTAINER_ID")}},
	}
	source := NewRobust(endpoint, "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var records []model.LogRecord
	result, err := source.Consume(ctx, identity, map[string]model.PartitionCursor{}, func(_ context.Context, page model.SourcePage) error {
		records = append(records, page.Records...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Capabilities.CursorReady() {
		t.Fatalf("incompatible live result: %#v", result.Capabilities)
	}
	if len(records) == 0 {
		t.Fatal("live query returned no eligible records")
	}
	for _, record := range records {
		if record.Pod != identity.Pods[0].Name || record.Container != identity.Pods[0].ContainerName {
			t.Fatalf("unexpected record identity: %#v", record)
		}
	}
}

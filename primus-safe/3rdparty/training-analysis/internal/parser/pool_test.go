package parser

import (
	"context"
	"testing"
	"time"

	"training-analysis/internal/model"
)

func TestPoolKeepsPodOnStableWorkerAndParsesDifferentPodsInParallel(t *testing.T) {
	command := "python3 ../../parser/worker.py"
	pool := NewPool(command)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := pool.Start(ctx, 2); err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	records := []model.LogRecord{
		{EvidenceID: "a", EventTime: time.Now().UTC(), Message: "Watchdog caught collective operation timeout", Pod: "worker-0", PodUID: "pod-a", ContainerID: "aaaaaaaaaaaa", Role: "worker"},
		{EvidenceID: "b", EventTime: time.Now().UTC(), Message: "Root Cause (first observed failure): exitcode : 1", Pod: "worker-1", PodUID: "pod-b", ContainerID: "bbbbbbbbbbbb", Role: "worker"},
	}
	if workerFor(records[0], 2) != workerFor(records[0], 2) {
		t.Fatal("worker routing is unstable")
	}
	result, err := pool.Analyze(ctx, "session-a", model.ParserState{}, records, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Observations) != 2 {
		t.Fatalf("observations=%#v", result.Observations)
	}
}

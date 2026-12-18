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

func TestTracebackHeaderSurvivesGoStateRoundTripWithoutDuplicate(t *testing.T) {
	pool := NewPool("python3 ../../parser/worker.py")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := pool.Start(ctx, 1); err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	header := model.LogRecord{
		EvidenceID: "header", EventTime: time.Now().UTC(), Pod: "failed-worker", PodUID: "old-pod-uid",
		ContainerID: "aaaaaaaaaaaa", DocumentID: "header-document", Index: "logs", IndexUUID: "index-uid",
		Message: "ERROR 11-19 09:20:18 [engine.py:10] Traceback (most recent call last):",
	}
	first, err := pool.Analyze(ctx, "session", model.ParserState{}, []model.LogRecord{header}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Observations) != 1 || first.Observations[0].Locator.DocumentID != "header-document" || first.Observations[0].PodUID != "old-pod-uid" {
		t.Fatalf("header=%#v", first)
	}
	if len(first.NextState) != 1 {
		t.Fatalf("state=%#v", first.NextState)
	}
	for _, frame := range first.NextState {
		if !frame.Emitted {
			t.Fatal("Go dropped emitted flag")
		}
	}
	terminal := header
	terminal.EvidenceID, terminal.DocumentID = "terminal", "terminal-document"
	terminal.Message = "ERROR 11-19 09:20:18 [engine.py:10] ValueError: bad input"
	second, err := pool.Analyze(ctx, "session", first.NextState, []model.LogRecord{terminal}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Observations) != 0 || len(second.NextState) != 0 {
		t.Fatalf("duplicate or unclosed frame: %#v", second)
	}
	unordered, err := pool.Analyze(ctx, "unordered", model.ParserState{}, []model.LogRecord{header}, false)
	if err != nil || len(unordered.Observations) != 1 || len(unordered.NextState) != 0 {
		t.Fatalf("unordered header=%#v err=%v", unordered, err)
	}
}

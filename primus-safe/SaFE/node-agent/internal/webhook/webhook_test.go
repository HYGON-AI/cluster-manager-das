package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

func TestLoadConfigRequiresHTTPSUnlessExplicit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webhook.env")
	if err := os.WriteFile(path, []byte("WEBHOOK_URL=http://example.invalid/hook\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadConfig(path); err == nil {
		t.Fatal("plain HTTP was accepted without opt-in")
	}
	if err := os.WriteFile(path, []byte("WEBHOOK_URL=http://example.invalid/hook\nWEBHOOK_ALLOW_INSECURE_HTTP=true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, enabled, err := LoadConfig(path); err != nil || !enabled {
		t.Fatalf("explicit HTTP opt-in rejected: %v", err)
	}
	if err := os.WriteFile(path, []byte("WEBHOOK_URL=https://example.invalid/hook\nWEBHOOK_OUTBOX_MAX_BYTES=1048575\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadConfig(path); err == nil {
		t.Fatal("undersized WEBHOOK_OUTBOX_MAX_BYTES was accepted")
	}
}

func TestDurableWebhookStateIsReadableButNotWritableByOtherUsers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "outbox")
	outbox, err := NewOutbox(dir, 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(outbox.pending, []byte("[]\n")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		dir:               0755,
		outbox.path:       0644,
		outbox.pending:    0644,
		outbox.deadLetter: 0644,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("mode %s = %04o, want %04o", path, got, want)
		}
	}
}

func TestLoadConfigAcceptsBoundedFeishuExecutionErrorTest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webhook.env")
	data := "WEBHOOK_URL=https://open.feishu.cn/open-apis/bot/v2/hook/redacted\n" +
		"WEBHOOK_PROVIDER=feishu\nWEBHOOK_NOTIFY_UNKNOWN_NODE=m09r2n10\nWEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID=301\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	config, enabled, err := LoadConfig(path)
	if err != nil || !enabled || config.Provider != "feishu" || config.NotifyUnknownNode != "m09r2n10" || config.NotifyUnknownID != "301" {
		t.Fatalf("unexpected config: %#v enabled=%v err=%v", config, enabled, err)
	}
	if err := os.WriteFile(path, []byte("WEBHOOK_URL=https://example.invalid\nWEBHOOK_NOTIFY_UNKNOWN_NODE=m09r2n10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadConfig(path); err == nil {
		t.Fatal("half-configured execution-error test target was accepted")
	}
}

func TestFeishuPayloadAndBusinessResponse(t *testing.T) {
	record := utils.ExecutionErrorRecord{Time: time.Date(2026, 8, 12, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600)), Node: "m09r2n10", MonitorID: "301", Script: "/checks/test.sh", ExitCode: 2, FailureReason: "tool missing"}
	event := NewExecutionErrorTestEvent(record)
	var received map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("feishu request unexpectedly used bearer authorization")
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer server.Close()
	if err := send(context.Background(), server.Client(), Config{URL: server.URL, Provider: "feishu", Token: "not-a-bearer"}, event); err != nil {
		t.Fatal(err)
	}
	if received["msg_type"] != "text" {
		t.Fatalf("unexpected feishu payload: %#v", received)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":19002,"msg":"bad payload"}`))
	}))
	defer bad.Close()
	if err := send(context.Background(), bad.Client(), Config{URL: bad.URL, Provider: "feishu"}, event); err == nil {
		t.Fatal("feishu business error was accepted as success")
	}
}

func TestPendingPreservesGlobalOrderAndFailsClosedAtCapacity(t *testing.T) {
	outbox, err := NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	first := NewEvent("t1", "fault", "n1", "999", "primus-safe.999", "r", "", "", now)
	second := NewEvent("t2", "fault", "n1", "001", "primus-safe.001", "r", "", "", now.Add(time.Second))
	encoded, _ := json.Marshal(record{Event: first, EnqueuedAt: now, NextAttempt: now})
	pendingOne, _ := json.MarshalIndent([]record{{Event: second, EnqueuedAt: now, NextAttempt: now}}, "", "  ")
	outbox.maxBytes = int64(max(len(encoded)+1, len(pendingOne)+1) + 32)
	if err := outbox.Enqueue(first); err != nil {
		t.Fatal(err)
	}
	if err := outbox.Enqueue(second); !errors.Is(err, ErrQueuedPending) {
		t.Fatalf("second event was not redirected to pending: %v", err)
	}
	// Simulate a crash boundary after main space became available but before a
	// pending flush. A newer event must still join pending, never overtake it.
	if err := writeRecords(outbox.path, nil); err != nil {
		t.Fatal(err)
	}
	third := NewEvent("t3", "recovery", "n1", "999", "primus-safe.999", "r", "", "", now.Add(2*time.Second))
	if err := outbox.Enqueue(third); !errors.Is(err, ErrOutboxCapacity) {
		t.Fatalf("full pending queue did not retain the event in core WAL: %v", err)
	}
	records, err := readRecords(outbox.path)
	if err != nil || len(records) != 0 {
		t.Fatalf("new event overtook pending: %#v %v", records, err)
	}
	outbox.mu.Lock()
	pending, err := outbox.readPendingLocked()
	outbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Event.EventID != second.EventID {
		t.Fatalf("capacity failure modified durable pending order: %#v", pending)
	}
}

func TestCorruptOutboxReportsDegradedInsteadOfDepthZero(t *testing.T) {
	outbox, err := NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outbox.path, []byte("not-json\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var reported error
	outbox.SetErrorHandler(func(err error) { reported = err })
	depth := 0
	outbox.processOne(context.Background(), &http.Client{}, Config{}, func(value int) { depth = value }, nil)
	if reported == nil || depth != -1 {
		t.Fatalf("corrupt outbox was silent: error=%v depth=%d", reported, depth)
	}
}

func TestNetworkSendDoesNotBlockConcurrentEnqueue(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	outbox, err := NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	first := NewEvent("first", "fault", "n1", "001", "primus-safe.001", "r", "", "", time.Now())
	if err := outbox.Enqueue(first); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		outbox.processOne(context.Background(), &http.Client{Timeout: 5 * time.Second}, Config{URL: server.URL}, nil, nil)
		close(done)
	}()
	<-started
	enqueued := make(chan error, 1)
	go func() {
		enqueued <- outbox.Enqueue(NewEvent("second", "recovery", "n1", "001", "primus-safe.001", "r", "", "", time.Now().Add(time.Second)))
	}()
	select {
	case err := <-enqueued:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("network request held outbox persistence mutex")
	}
	close(release)
	<-done
	depth, err := outbox.Depth()
	if err != nil || depth != 1 {
		t.Fatalf("unexpected remaining depth %d: %v", depth, err)
	}
}

func TestRunCancellationWaitsForInflightSenderToExit(t *testing.T) {
	started := make(chan struct{})
	handlerRelease := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-handlerRelease:
		}
	}))
	defer server.Close()
	outbox, err := NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.Enqueue(NewEvent("slow", "fault", "n1", "001", "primus-safe.001", "r", "", "", time.Now())); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		outbox.Run(ctx, Config{URL: server.URL, Timeout: time.Minute}, nil, nil)
		close(done)
	}()
	<-started
	cancel()
	select {
	case <-done:
		close(handlerRelease)
	case <-time.After(2 * time.Second):
		close(handlerRelease)
		t.Fatal("sender did not exit after cancellation; lease release would race state writes")
	}
}

func TestOutboxDeliversAndDrains(t *testing.T) {
	received := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("missing bearer header")
		}
		received <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	outbox, err := NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	event := NewEvent("transition", "fault", "n1", "001", "primus-safe.001", "reason", "message", "taint", time.Now())
	if err := outbox.Enqueue(event); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go outbox.Run(ctx, Config{URL: server.URL, Token: "secret", AllowInsecureHTTP: true, Timeout: time.Second}, nil, nil)
	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("webhook was not delivered")
	}
	time.Sleep(100 * time.Millisecond)
	depth, err := outbox.Depth()
	if err != nil || depth != 0 {
		t.Fatalf("outbox depth=%d err=%v", depth, err)
	}
}

func TestTransportFailureNeverPersistsWebhookURLSecrets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	secretURL := server.URL + "/hook/PATH_SECRET?access_token=QUERY_SECRET"
	server.Close()
	outbox, err := NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.Enqueue(NewEvent("secret-test", "fault", "n1", "001", "primus-safe.001", "r", "", "", time.Now())); err != nil {
		t.Fatal(err)
	}
	outbox.processOne(context.Background(), &http.Client{Timeout: time.Second}, Config{URL: secretURL}, nil, nil)
	records, err := readRecords(outbox.path)
	if err != nil || len(records) != 1 {
		t.Fatalf("read retry record: %#v %v", records, err)
	}
	if records[0].LastError != "webhook transport failed" {
		t.Fatalf("transport error was not reduced to a safe category: %q", records[0].LastError)
	}
	raw, err := os.ReadFile(outbox.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"PATH_SECRET", "QUERY_SECRET", "access_token"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("webhook URL secret leaked into persistent state: %s", secret)
		}
	}
}

func TestDeadLetterMovesOnlyTheEventThatExhaustedRetries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	outbox, err := NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	events := []Event{
		NewEvent("fault-1", "fault", "n1", "001", "primus-safe.001", "r", "", "", time.Now()),
		NewEvent("other", "fault", "n1", "002", "primus-safe.002", "r", "", "", time.Now().Add(time.Second)),
		NewEvent("recovery-1", "recovery", "n1", "001", "primus-safe.001", "r", "", "", time.Now().Add(2*time.Second)),
	}
	for _, event := range events {
		if err := outbox.Enqueue(event); err != nil {
			t.Fatal(err)
		}
	}
	records, err := readRecords(outbox.path)
	if err != nil {
		t.Fatal(err)
	}
	records[0].EnqueuedAt = time.Now().Add(-maxDeliveryAge - time.Minute)
	if err := writeRecords(outbox.path, records); err != nil {
		t.Fatal(err)
	}
	deadCount := 0
	outbox.processOne(context.Background(), &http.Client{Timeout: time.Second}, Config{URL: server.URL}, nil, func() { deadCount++ })
	remaining, err := readRecords(outbox.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 || remaining[0].Event.MonitorID != "002" ||
		remaining[1].Event.EventType != "recovery" || deadCount != 1 {
		t.Fatalf("an unattempted successor was dead-lettered: remaining=%#v dead=%d", remaining, deadCount)
	}
	dead, err := readRecords(outbox.deadLetter)
	if err != nil {
		t.Fatal(err)
	}
	if len(dead) != 1 || dead[0].Event.EventType != "fault" {
		t.Fatalf("dead-letter contains an unattempted successor: %#v", dead)
	}
}

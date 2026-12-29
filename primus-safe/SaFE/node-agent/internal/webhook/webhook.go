package webhook

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	internaltimezone "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/timezone"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

const (
	SchemaVersion        = "primus-safe.node-agent.webhook/v1"
	defaultMaxBytes      = int64(10 * 1024 * 1024)
	defaultMaxResponse   = int64(64 * 1024)
	maxDeliveryAge       = 24 * time.Hour
	durableDirectoryMode = os.FileMode(0755)
	durableFileMode      = os.FileMode(0644)
)

var ErrQueuedPending = errors.New("webhook outbox full; intent stored in ordered pending state")
var ErrOutboxCapacity = errors.New("webhook outbox and pending queue are full; intent was not persisted")

type Config struct {
	URL               string
	Token             string
	Provider          string
	NotifyUnknownNode string
	NotifyUnknownID   string
	AllowInsecureHTTP bool
	Timeout           time.Duration
	OutboxMaxBytes    int64
}

func LoadConfig(path string) (Config, bool, error) {
	if strings.TrimSpace(path) == "" {
		return Config{}, false, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	defer f.Close()
	values := make(map[string]string)
	scanner := bufio.NewScanner(io.LimitReader(f, 64*1024))
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		parts := strings.SplitN(text, "=", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
			return Config{}, false, fmt.Errorf("invalid webhook config line %d", line)
		}
		key := strings.TrimSpace(parts[0])
		if _, duplicate := values[key]; duplicate {
			return Config{}, false, fmt.Errorf("duplicate webhook key %s", key)
		}
		switch key {
		case "WEBHOOK_URL", "WEBHOOK_TOKEN", "WEBHOOK_PROVIDER", "WEBHOOK_NOTIFY_UNKNOWN_NODE", "WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID", "WEBHOOK_ALLOW_INSECURE_HTTP", "WEBHOOK_TIMEOUT_SECONDS", "WEBHOOK_OUTBOX_MAX_BYTES":
		default:
			return Config{}, false, fmt.Errorf("unknown webhook key %s", key)
		}
		values[key] = strings.TrimSpace(parts[1])
	}
	if err := scanner.Err(); err != nil {
		return Config{}, false, err
	}
	if values["WEBHOOK_URL"] == "" {
		return Config{}, false, fmt.Errorf("WEBHOOK_URL is required when webhook config exists")
	}
	provider := defaultValue(values["WEBHOOK_PROVIDER"], "generic")
	if provider != "generic" && provider != "feishu" {
		return Config{}, false, fmt.Errorf("WEBHOOK_PROVIDER must be generic or feishu")
	}
	unknownNode := values["WEBHOOK_NOTIFY_UNKNOWN_NODE"]
	unknownID := values["WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID"]
	if (unknownNode == "") != (unknownID == "") {
		return Config{}, false, fmt.Errorf("WEBHOOK_NOTIFY_UNKNOWN_NODE and WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID must be configured together")
	}
	if unknownNode != "" && (!safeNodeName(unknownNode) || !safeMonitorID(unknownID)) {
		return Config{}, false, fmt.Errorf("invalid execution-error test target")
	}
	allowHTTP, err := strconv.ParseBool(defaultValue(values["WEBHOOK_ALLOW_INSECURE_HTTP"], "false"))
	if err != nil {
		return Config{}, false, fmt.Errorf("WEBHOOK_ALLOW_INSECURE_HTTP: %w", err)
	}
	timeoutSeconds, err := strconv.Atoi(defaultValue(values["WEBHOOK_TIMEOUT_SECONDS"], "10"))
	if err != nil || timeoutSeconds < 1 || timeoutSeconds > 60 {
		return Config{}, false, fmt.Errorf("WEBHOOK_TIMEOUT_SECONDS must be between 1 and 60")
	}
	parsed, err := url.Parse(values["WEBHOOK_URL"])
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return Config{}, false, fmt.Errorf("invalid WEBHOOK_URL")
	}
	if parsed.Scheme != "https" && !(allowHTTP && parsed.Scheme == "http") {
		return Config{}, false, fmt.Errorf("WEBHOOK_URL must use https (or explicitly enable insecure http)")
	}
	outboxMaxBytes, err := strconv.ParseInt(defaultValue(values["WEBHOOK_OUTBOX_MAX_BYTES"], strconv.FormatInt(defaultMaxBytes, 10)), 10, 64)
	if err != nil || outboxMaxBytes < 1024*1024 || outboxMaxBytes > 1024*1024*1024 {
		return Config{}, false, fmt.Errorf("WEBHOOK_OUTBOX_MAX_BYTES must be between 1048576 and 1073741824")
	}
	return Config{
		URL: parsed.String(), Token: values["WEBHOOK_TOKEN"], Provider: provider,
		NotifyUnknownNode: unknownNode, NotifyUnknownID: unknownID, AllowInsecureHTTP: allowHTTP,
		Timeout: time.Duration(timeoutSeconds) * time.Second, OutboxMaxBytes: outboxMaxBytes,
	}, true, nil
}

func safeNodeName(value string) bool {
	if value == "" || len(value) > 253 || ((value[0] < 'a' || value[0] > 'z') && (value[0] < '0' || value[0] > '9')) {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '-' && character != '.' {
			return false
		}
	}
	last := value[len(value)-1]
	return (last >= 'a' && last <= 'z') || (last >= '0' && last <= '9')
}

func safeMonitorID(value string) bool {
	if len(value) != 3 {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

type Event struct {
	SchemaVersion  string    `json:"schemaVersion"`
	EventID        string    `json:"eventId"`
	EventType      string    `json:"eventType"`
	Node           string    `json:"node"`
	MonitorID      string    `json:"monitorId"`
	ConditionType  string    `json:"conditionType"`
	Reason         string    `json:"reason"`
	Message        string    `json:"message,omitempty"`
	TransitionTime time.Time `json:"transitionTime"`
	Action         string    `json:"action,omitempty"`
}

func NewEvent(transitionID, eventType, node, monitorID, conditionType, reason, message, action string, at time.Time) Event {
	digest := sha256.Sum256([]byte(transitionID + "\x00webhook-v1"))
	return Event{
		SchemaVersion: SchemaVersion,
		EventID:       hex.EncodeToString(digest[:]), EventType: eventType, Node: node,
		MonitorID: monitorID, ConditionType: conditionType, Reason: reason,
		Message: message, TransitionTime: internaltimezone.InBeijing(at), Action: action,
	}
}

func NewExecutionErrorTestEvent(record utils.ExecutionErrorRecord) Event {
	identity := fmt.Sprintf("%s\x00%s\x00execution-error-test\x00%d", record.Node, record.MonitorID, record.Time.UnixNano())
	message := fmt.Sprintf("脚本=%s；退出码=%d；失败原因=%s", utils.ExecutionScriptDisplay(record), record.ExitCode, record.FailureReason)
	return NewEvent(identity, "execution-error-test", record.Node, record.MonitorID, "",
		"PrimusNodeAgentExecutionError", utils.RedactTextLimit(message, 4096), "", record.Time)
}

type record struct {
	Event       Event     `json:"event"`
	EnqueuedAt  time.Time `json:"enqueuedAt"`
	Attempts    int       `json:"attempts"`
	NextAttempt time.Time `json:"nextAttempt"`
	LastError   string    `json:"lastError,omitempty"`
	Coalesced   int       `json:"coalesced,omitempty"`
}

type deliveryError struct {
	kind   string
	status int
}

func (e *deliveryError) Error() string {
	if e.status != 0 {
		return fmt.Sprintf("webhook returned HTTP %d", e.status)
	}
	return e.kind
}

type Outbox struct {
	dir        string
	path       string
	pending    string
	deadLetter string
	maxBytes   int64
	mu         sync.Mutex
	onError    func(error)
}

func (o *Outbox) SetErrorHandler(handler func(error)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.onError = handler
}

func (o *Outbox) report(err error) {
	if o.onError != nil {
		o.onError(err)
	}
}

func NewOutbox(dir string, maxBytes int64) (*Outbox, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("outbox directory must be absolute")
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	if err := os.MkdirAll(dir, durableDirectoryMode); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, durableDirectoryMode); err != nil {
		return nil, err
	}
	out := &Outbox{
		dir: dir, path: filepath.Join(dir, "webhook-outbox.jsonl"),
		pending:    filepath.Join(dir, "webhook-pending.json"),
		deadLetter: filepath.Join(dir, "webhook-dead-letter.jsonl"), maxBytes: maxBytes,
	}
	created := false
	for _, path := range []string{out.path, out.deadLetter} {
		_, statErr := os.Stat(path)
		wasMissing := errors.Is(statErr, os.ErrNotExist)
		if statErr != nil && !wasMissing {
			return nil, statErr
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, durableFileMode)
		if err != nil {
			return nil, err
		}
		if err := f.Chmod(durableFileMode); err != nil {
			f.Close()
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
		created = created || wasMissing
	}
	if created {
		if err := syncDirectory(dir); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (o *Outbox) Enqueue(event Event) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := internaltimezone.Now()
	value := record{Event: event, EnqueuedAt: now, NextAttempt: now}
	records, err := readRecords(o.path)
	if err != nil {
		o.report(err)
		return err
	}
	pending, err := o.readPendingLocked()
	if err != nil {
		o.report(err)
		return err
	}
	if containsEvent(records, event.EventID) || containsEvent(pending, event.EventID) {
		o.report(nil)
		return nil
	}
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	info, err := os.Stat(o.path)
	if err != nil {
		return err
	}
	// Once pending exists it is the global successor queue. Allowing a newer
	// event back into a partially drained main file would overtake older events.
	if len(pending) != 0 || info.Size()+int64(len(line)+1) > o.maxBytes {
		if err := o.storePendingLocked(value, pending); err != nil {
			o.report(err)
			return err
		}
		o.report(nil)
		return ErrQueuedPending
	}
	err = appendDurable(o.path, append(line, '\n'))
	o.report(err)
	return err
}

func (o *Outbox) Depth() (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	records, err := readRecords(o.path)
	if err != nil {
		return 0, err
	}
	pending, err := o.readPendingLocked()
	return len(records) + len(pending), err
}

func (o *Outbox) Run(ctx context.Context, cfg Config, onDepth func(int), onDeadLetter func()) {
	client := &http.Client{
		Timeout:       cfg.Timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return errors.New("redirects are forbidden") },
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			wait := o.processOne(ctx, client, cfg, onDepth, onDeadLetter)
			if wait < time.Second {
				wait = time.Second
			}
			timer.Reset(wait)
		}
	}
}

func (o *Outbox) processOne(ctx context.Context, client *http.Client, cfg Config, onDepth func(int), onDeadLetter func()) time.Duration {
	o.mu.Lock()
	records, err := readRecords(o.path)
	if err != nil {
		o.report(err)
		o.mu.Unlock()
		if onDepth != nil {
			onDepth(-1)
		}
		return 5 * time.Second
	}
	if len(records) == 0 {
		err = o.flushPendingLocked()
		o.report(err)
		o.mu.Unlock()
		if err != nil {
			if onDepth != nil {
				onDepth(-1)
			}
			return 5 * time.Second
		}
		if onDepth != nil {
			onDepth(0)
		}
		return time.Second
	}
	if onDepth != nil {
		onDepth(len(records))
	}
	current := records[0]
	if wait := time.Until(current.NextAttempt); wait > 0 {
		o.mu.Unlock()
		return wait
	}
	// Do not hold the persistence mutex across a network request. Enqueue may
	// safely append behind the immutable head while this record is in flight.
	o.mu.Unlock()
	err = send(ctx, client, cfg, current.Event)

	o.mu.Lock()
	defer o.mu.Unlock()
	records, readErr := readRecords(o.path)
	if readErr != nil {
		o.report(readErr)
		if onDepth != nil {
			onDepth(-1)
		}
		return 5 * time.Second
	}
	if len(records) == 0 || records[0].Event.EventID != current.Event.EventID {
		casErr := fmt.Errorf("webhook outbox head changed while event %s was in flight", current.Event.EventID)
		o.report(casErr)
		return time.Second
	}
	if err == nil {
		if rewriteErr := writeRecords(o.path, records[1:]); rewriteErr != nil {
			o.report(rewriteErr)
			return time.Second
		}
		if flushErr := o.flushPendingLocked(); flushErr != nil {
			o.report(flushErr)
			return time.Second
		}
		o.report(nil)
		return 0
	}
	current.Attempts++
	// Never persist url.Error.Error(): it embeds the complete request URL, and
	// many webhook providers place credentials in the path or query string.
	current.LastError = safeDeliveryError(err)
	if time.Since(current.EnqueuedAt) >= maxDeliveryAge {
		line, _ := json.Marshal(current)
		if appendErr := o.rotateAndAppendDeadLetterLocked(append(line, '\n')); appendErr != nil {
			o.report(appendErr)
			return time.Second
		}
		if rewriteErr := writeRecords(o.path, records[1:]); rewriteErr != nil {
			o.report(rewriteErr)
			return time.Second
		}
		if onDeadLetter != nil {
			onDeadLetter()
		}
		o.report(nil)
		return 0
	}
	backoff := time.Second * time.Duration(1<<min(current.Attempts, 10))
	if backoff > 15*time.Minute {
		backoff = 15 * time.Minute
	}
	backoff += time.Duration(rand.Int63n(int64(backoff/2 + 1)))
	current.NextAttempt = internaltimezone.Now().Add(backoff)
	records[0] = current
	if writeErr := writeRecords(o.path, records); writeErr != nil {
		o.report(writeErr)
		return time.Second
	}
	o.report(nil)
	return backoff
}

func send(ctx context.Context, client *http.Client, cfg Config, event Event) error {
	payload, err := marshalPayload(cfg, event)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(payload))
	if err != nil {
		return &deliveryError{kind: "webhook request configuration is invalid"}
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Provider != "feishu" && cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return &deliveryError{kind: "webhook request canceled"}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return &deliveryError{kind: "webhook request timed out"}
		}
		return &deliveryError{kind: "webhook transport failed"}
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, defaultMaxResponse+1))
	if readErr != nil {
		return &deliveryError{kind: "webhook response read failed"}
	}
	if int64(len(body)) > defaultMaxResponse {
		return &deliveryError{kind: "webhook response exceeded size limit"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &deliveryError{status: resp.StatusCode}
	}
	if cfg.Provider == "feishu" {
		if err := validateFeishuResponse(body); err != nil {
			return err
		}
	}
	return nil
}

func marshalPayload(cfg Config, event Event) ([]byte, error) {
	if cfg.Provider != "feishu" {
		return json.Marshal(event)
	}
	label := "节点故障"
	switch event.EventType {
	case "recovery":
		label = "节点恢复"
	case "execution-error-test":
		label = "执行异常测试"
	}
	text := fmt.Sprintf("[Primus Node Agent] %s\n节点：%s\n检查 ID：%s\n时间：%s\n原因：%s",
		label, event.Node, event.MonitorID, event.TransitionTime.Format(time.RFC3339), event.Message)
	return json.Marshal(map[string]interface{}{
		"msg_type": "text",
		"content":  map[string]string{"text": utils.RedactTextLimit(text, 16*1024)},
	})
}

func validateFeishuResponse(body []byte) error {
	var response struct {
		Code       *int `json:"code"`
		StatusCode *int `json:"StatusCode"`
	}
	if len(body) == 0 || json.Unmarshal(body, &response) != nil {
		return &deliveryError{kind: "feishu webhook returned an invalid response"}
	}
	if response.Code != nil && *response.Code == 0 {
		return nil
	}
	if response.StatusCode != nil && *response.StatusCode == 0 {
		return nil
	}
	return &deliveryError{kind: "feishu webhook rejected the message"}
}

func safeDeliveryError(err error) string {
	var delivery *deliveryError
	if errors.As(err, &delivery) {
		return truncate(delivery.Error(), 512)
	}
	if errors.Is(err, context.Canceled) {
		return "webhook request canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "webhook request timed out"
	}
	return "webhook delivery failed"
}

func (o *Outbox) storePendingLocked(value record, pending []record) error {
	pending = append(pending, value)
	data, err := json.MarshalIndent(pending, "", "  ")
	if err != nil {
		return err
	}
	if int64(len(data)+1) > o.maxBytes {
		return ErrOutboxCapacity
	}
	return atomicWrite(o.pending, append(data, '\n'))
}

func (o *Outbox) readPendingLocked() ([]record, error) {
	data, err := os.ReadFile(o.pending)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pending []record
	if err := json.Unmarshal(data, &pending); err != nil {
		return nil, fmt.Errorf("corrupt webhook pending state (left in place): %w", err)
	}
	return pending, nil
}

func (o *Outbox) flushPendingLocked() error {
	pending, err := o.readPendingLocked()
	if err != nil || len(pending) == 0 {
		return err
	}
	records, err := readRecords(o.path)
	if err != nil {
		return err
	}
	consumed := 0
	for consumed < len(pending) {
		line, _ := json.Marshal(pending[consumed])
		if containsEvent(records, pending[consumed].Event.EventID) {
			consumed++
			continue
		}
		info, statErr := os.Stat(o.path)
		if statErr != nil {
			return statErr
		}
		if info.Size()+int64(len(line)+1) > o.maxBytes {
			break
		}
		if err := appendDurable(o.path, append(line, '\n')); err != nil {
			return err
		}
		records = append(records, pending[consumed])
		consumed++
	}
	pending = pending[consumed:]
	if len(pending) == 0 {
		if err := os.Remove(o.pending); err != nil {
			return err
		}
		return syncDirectory(filepath.Dir(o.pending))
	}
	next, _ := json.MarshalIndent(pending, "", "  ")
	return atomicWrite(o.pending, append(next, '\n'))
}

func containsEvent(values []record, eventID string) bool {
	for _, value := range values {
		if value.Event.EventID == eventID {
			return true
		}
	}
	return false
}

func (o *Outbox) rotateAndAppendDeadLetterLocked(line []byte) error {
	info, err := os.Stat(o.deadLetter)
	if err != nil {
		return err
	}
	if info.Size()+int64(len(line)) > defaultMaxBytes {
		oldest := o.deadLetter + ".4"
		if err := os.Remove(oldest); err == nil {
			if err := syncDirectory(filepath.Dir(o.deadLetter)); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for i := 3; i >= 1; i-- {
			oldPath := fmt.Sprintf("%s.%d", o.deadLetter, i)
			newPath := fmt.Sprintf("%s.%d", o.deadLetter, i+1)
			if _, statErr := os.Stat(oldPath); statErr == nil {
				if err := os.Rename(oldPath, newPath); err != nil {
					return err
				}
				if err := syncDirectory(filepath.Dir(o.deadLetter)); err != nil {
					return err
				}
			}
		}
		if err := os.Rename(o.deadLetter, o.deadLetter+".1"); err != nil {
			return err
		}
		if err := syncDirectory(filepath.Dir(o.deadLetter)); err != nil {
			return err
		}
	}
	return appendDurable(o.deadLetter, line)
}

func readRecords(path string) ([]record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var records []record
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if len(scanner.Bytes()) == 0 {
			continue
		}
		var value record
		if err := json.Unmarshal(scanner.Bytes(), &value); err != nil {
			return nil, fmt.Errorf("corrupt webhook outbox (left in place): %w", err)
		}
		records = append(records, value)
	}
	return records, scanner.Err()
}

func writeRecords(path string, records []record) error {
	var data []byte
	for _, value := range records {
		line, err := json.Marshal(value)
		if err != nil {
			return err
		}
		data = append(data, line...)
		data = append(data, '\n')
	}
	return atomicWrite(path, data)
}

func appendDurable(path string, data []byte) error {
	_, statErr := os.Stat(path)
	created := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !created {
		return statErr
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, durableFileMode)
	if err != nil {
		return err
	}
	if err := f.Chmod(durableFileMode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if created {
		return syncDirectory(filepath.Dir(path))
	}
	return nil
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".webhook-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(durableFileMode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func truncate(value string, limit int) string {
	return utils.TruncateUTF8Bytes(value, limit)
}

func defaultValue(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

package utils

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultExecutionLogBytes = int64(10 * 1024 * 1024)
	DefaultExecutionLogFiles = 5
	redactedTextMaxBytes     = 4096
)

type ExecutionErrorRecord struct {
	Time           time.Time `json:"time"`
	Node           string    `json:"node"`
	MonitorID      string    `json:"monitorId"`
	Script         string    `json:"script"`
	Arguments      []string  `json:"arguments"`
	ExitCode       int       `json:"exitCode"`
	Signal         string    `json:"signal,omitempty"`
	TimeoutSeconds int       `json:"timeoutSeconds"`
	FailureReason  string    `json:"failureReason"`
	Truncated      bool      `json:"outputTruncated,omitempty"`
}

type ExecutionLogger struct {
	path     string
	maxBytes int64
	keep     int
	mu       sync.Mutex
}

func NewExecutionLogger(path string, maxBytes int64, keep int) (*ExecutionLogger, error) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, fmt.Errorf("execution log path must be absolute")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultExecutionLogBytes
	}
	if keep <= 0 {
		keep = DefaultExecutionLogFiles
	}
	if err := prepareReadableLogSet(path, keep); err != nil {
		return nil, fmt.Errorf("prepare execution log directory: %w", err)
	}
	probe, created, err := openReadableLogAppend(path)
	if err != nil {
		return nil, fmt.Errorf("execution log is not writable: %w", err)
	}
	if err := probe.Close(); err != nil {
		return nil, err
	}
	if created {
		if err := syncDirectory(filepath.Dir(path)); err != nil {
			return nil, err
		}
	}
	return &ExecutionLogger{path: path, maxBytes: maxBytes, keep: keep}, nil
}

func (l *ExecutionLogger) Write(record ExecutionErrorRecord) error {
	if l == nil {
		return fmt.Errorf("execution logger is nil")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if err := l.rotateIfNeeded(int64(len(line))); err != nil {
		return err
	}
	f, created, err := openReadableLogAppend(l.path)
	if err != nil {
		return err
	}
	defer f.Close()
	if created {
		if err := syncDirectory(filepath.Dir(l.path)); err != nil {
			return err
		}
	}
	if err := lockFile(f); err != nil {
		return err
	}
	defer unlockFile(f)
	if _, err := f.Write(line); err != nil {
		return err
	}
	return f.Sync()
}

func (l *ExecutionLogger) rotateIfNeeded(incoming int64) error {
	exists, err := validateReadableLogFile(l.path)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	info, err := os.Lstat(l.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err != nil || info.Size()+incoming <= l.maxBytes {
		return nil
	}
	lastBackup := l.keep - 1
	if lastBackup == 0 {
		if err := removeReadableLogIfPresent(l.path); err != nil {
			return err
		}
		return syncDirectory(filepath.Dir(l.path))
	}
	lastPath := fmt.Sprintf("%s.%d", l.path, lastBackup)
	lastExists, err := validateReadableLogFile(lastPath)
	if err != nil {
		return err
	}
	if lastExists {
		if err := removeReadableLogIfPresent(lastPath); err != nil {
			return err
		}
		if err := syncDirectory(filepath.Dir(l.path)); err != nil {
			return err
		}
	}
	for i := lastBackup - 1; i >= 1; i-- {
		oldPath := fmt.Sprintf("%s.%d", l.path, i)
		newPath := fmt.Sprintf("%s.%d", l.path, i+1)
		oldExists, statErr := validateReadableLogFile(oldPath)
		if statErr != nil {
			return statErr
		}
		if oldExists {
			if renameErr := renameReadableLog(oldPath, newPath); renameErr != nil {
				return renameErr
			}
			if err := syncDirectory(filepath.Dir(l.path)); err != nil {
				return err
			}
		}
	}
	if err := renameReadableLog(l.path, l.path+".1"); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(l.path))
}

// RedactArguments never falls back to exposing literals. A missing or
// mismatched sensitivity vector redacts every argument.
func RedactArguments(arguments []string, sensitivity []string) []string {
	redacted := make([]string, len(arguments))
	metadataValid := len(arguments) == len(sensitivity)
	for i, value := range arguments {
		if !metadataValid || sensitivity[i] != "public" {
			redacted[i] = "[REDACTED]"
			continue
		}
		redacted[i] = RedactText(value)
	}
	return redacted
}

// RedactText provides a final sink-side guard for common credential forms.
func RedactText(value string) string {
	return RedactTextLimit(value, redactedTextMaxBytes)
}

// RedactTextLimit applies the common credential guard and a UTF-8-safe byte
// limit in one idempotent operation.
func RedactTextLimit(value string, maxBytes int) string {
	for _, marker := range []string{"authorization:", "bearer ", "token=", "password=", "secret="} {
		if strings.Contains(strings.ToLower(value), marker) {
			return "[REDACTED]"
		}
	}
	return LimitUTF8Bytes(value, maxBytes)
}

// ExecutionScriptDisplay returns a label without changing the execution/audit path.
// The raw Script field remains available for exact diagnosis and is never executed
// from this display value.
func ExecutionScriptDisplay(record ExecutionErrorRecord) string {
	if !strings.EqualFold(os.Getenv("PRIMUS_SAFE_PLATFORM"), "legacy") && record.MonitorID == "010" {
		return "HSL link check (monitor 010)"
	}
	return filepath.Base(record.Script)
}

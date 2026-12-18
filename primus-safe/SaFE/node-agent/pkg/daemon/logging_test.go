package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
)

func TestInitLoggingWritesEachSeverityOnceToFileAndStderr(t *testing.T) {
	state := klog.CaptureState()
	oldStderr := os.Stderr
	stderr, err := os.CreateTemp(t.TempDir(), "stderr-*.log")
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = stderr
	t.Cleanup(func() {
		state.Restore()
		os.Stderr = oldStderr
		_ = stderr.Close()
	})

	logPath := filepath.Join(t.TempDir(), "node-agent.log")
	d := &Daemon{opts: &types.Options{LogfilePath: logPath, LogFileSize: 1}}
	if err := d.initLogging(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		state.Restore()
		if d.logFile != nil {
			_ = d.logFile.Close()
		}
	})

	markers := []string{
		"dual-sink-info-7f6e",
		"dual-sink-warning-7f6e",
		"dual-sink-error-7f6e",
	}
	klog.Info(markers[0])
	klog.Warning(markers[1])
	klog.Error(markers[2])
	klog.Flush()
	if err := stderr.Sync(); err != nil {
		t.Fatal(err)
	}

	fileData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	stderrData, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range markers {
		if count := strings.Count(string(fileData), marker); count != 1 {
			t.Errorf("file count for %q = %d, want 1; output=%q", marker, count, fileData)
		}
		if count := strings.Count(string(stderrData), marker); count != 1 {
			t.Errorf("stderr count for %q = %d, want 1; output=%q", marker, count, stderrData)
		}
	}
}

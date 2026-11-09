package utils

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// RotatingWriter is a bounded process-log sink. It keeps the current file plus
// keep-1 numbered backups and opens the file only for each write, so rotation
// never leaves klog writing through a renamed descriptor.
type RotatingWriter struct {
	path     string
	maxBytes int64
	keep     int
	mu       sync.Mutex
	closed   bool
}

func NewRotatingWriter(path string, maxBytes int64, keep int) (*RotatingWriter, error) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, fmt.Errorf("rotating log path must be absolute")
	}
	if maxBytes <= 0 || keep < 1 {
		return nil, fmt.Errorf("rotating log size and retention must be positive")
	}
	if err := prepareReadableLogSet(path, keep); err != nil {
		return nil, err
	}
	f, created, err := openReadableLogAppend(path)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if created {
		if err := syncDirectory(filepath.Dir(path)); err != nil {
			return nil, err
		}
	}
	return &RotatingWriter{path: path, maxBytes: maxBytes, keep: keep}, nil
}

func (w *RotatingWriter) Write(data []byte) (int, error) {
	if w == nil {
		return 0, fmt.Errorf("rotating writer is nil")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if err := w.rotateIfNeeded(int64(len(data))); err != nil {
		return 0, err
	}
	f, created, err := openReadableLogAppend(w.path)
	if err != nil {
		return 0, err
	}
	if created {
		if err := syncDirectory(filepath.Dir(w.path)); err != nil {
			_ = f.Close()
			return 0, err
		}
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return 0, err
	}
	n, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	unlockErr := unlockFile(f)
	closeErr := f.Close()
	if writeErr != nil {
		return n, writeErr
	}
	if unlockErr != nil {
		return n, unlockErr
	}
	if closeErr != nil {
		return n, closeErr
	}
	return n, nil
}

func (w *RotatingWriter) rotateIfNeeded(incoming int64) error {
	exists, err := validateReadableLogFile(w.path)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	info, err := os.Lstat(w.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err != nil || info.Size()+incoming <= w.maxBytes {
		return nil
	}
	lastBackup := w.keep - 1
	if lastBackup == 0 {
		if err := removeReadableLogIfPresent(w.path); err != nil {
			return err
		}
		return syncDirectory(filepath.Dir(w.path))
	}
	oldest := fmt.Sprintf("%s.%d", w.path, lastBackup)
	oldestExists, err := validateReadableLogFile(oldest)
	if err != nil {
		return err
	}
	if oldestExists {
		if err := removeReadableLogIfPresent(oldest); err != nil {
			return err
		}
		if err := syncDirectory(filepath.Dir(w.path)); err != nil {
			return err
		}
	}
	for index := lastBackup - 1; index >= 1; index-- {
		oldPath := fmt.Sprintf("%s.%d", w.path, index)
		newPath := fmt.Sprintf("%s.%d", w.path, index+1)
		oldExists, err := validateReadableLogFile(oldPath)
		if err != nil {
			return err
		}
		if oldExists {
			if err := renameReadableLog(oldPath, newPath); err != nil {
				return err
			}
			if err := syncDirectory(filepath.Dir(w.path)); err != nil {
				return err
			}
		}
	}
	if err := renameReadableLog(w.path, w.path+".1"); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(w.path))
}

func (w *RotatingWriter) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	return nil
}

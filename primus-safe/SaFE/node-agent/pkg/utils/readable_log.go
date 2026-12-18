package utils

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	readableLogDirectoryMode os.FileMode = 0755
	readableLogFileMode      os.FileMode = 0644
)

// prepareReadableLogSet validates and migrates only the explicitly named
// current log and its supported numeric rotations. It never walks a directory.
func prepareReadableLogSet(path string, keep int) error {
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, readableLogDirectoryMode); err != nil {
			return err
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("readable log directory must be a non-symlink directory: %s", dir)
	}
	if err := validateReadableLogOwnership(info, dir, false); err != nil {
		return err
	}
	if info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("readable log directory must not be group/other-writable: %s", dir)
	}
	candidates := make([]string, keep)
	existing := make([]bool, keep)
	for index := 0; index < keep; index++ {
		candidate := path
		if index != 0 {
			candidate = fmt.Sprintf("%s.%d", path, index)
		}
		candidates[index] = candidate
		exists, err := validateReadableLogFile(candidate)
		if err != nil {
			return err
		}
		existing[index] = exists
	}
	info, err = os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("readable log directory changed type during permission migration: %s", dir)
	}
	// MkdirAll and OpenFile are affected by the process umask. Apply the public
	// read/traverse contract explicitly while retaining root-only writes. File
	// validation completes before the first compatibility chmod.
	if err := os.Chmod(dir, readableLogDirectoryMode); err != nil {
		return err
	}
	for index, candidate := range candidates {
		if !existing[index] {
			continue
		}
		if exists, err := validateReadableLogFile(candidate); err != nil {
			return err
		} else if !exists {
			return fmt.Errorf("readable log disappeared during permission migration: %s", candidate)
		}
		if err := os.Chmod(candidate, readableLogFileMode); err != nil {
			return err
		}
	}
	return nil
}

// validateReadableLogFile uses Lstat so a log-looking symlink is rejected
// rather than followed. The containing directory is 0755/root-owned in the
// deployment, so non-root readers cannot race replacement of an entry.
func validateReadableLogFile(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return false, fmt.Errorf("readable log path must be a non-symlink regular file: %s", path)
	}
	if err := validateReadableLogOwnership(info, path, true); err != nil {
		return false, err
	}
	return true, nil
}

func openReadableLogAppend(path string) (*os.File, bool, error) {
	exists, err := validateReadableLogFile(path)
	if err != nil {
		return nil, false, err
	}
	flags := os.O_APPEND | os.O_WRONLY
	if !exists {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, readableLogFileMode)
	if err != nil {
		return nil, false, err
	}
	openedInfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, false, err
	}
	if err := validateReadableLogOwnership(openedInfo, path, true); err != nil {
		_ = f.Close()
		return nil, false, err
	}
	if err := f.Chmod(readableLogFileMode); err != nil {
		_ = f.Close()
		return nil, false, err
	}
	return f, !exists, nil
}

func removeReadableLogIfPresent(path string) error {
	exists, err := validateReadableLogFile(path)
	if err != nil || !exists {
		return err
	}
	return os.Remove(path)
}

func renameReadableLog(oldPath, newPath string) error {
	exists, err := validateReadableLogFile(oldPath)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	newExists, err := validateReadableLogFile(newPath)
	if err != nil {
		return err
	}
	if newExists {
		return fmt.Errorf("refusing to overwrite readable log rotation: %s", newPath)
	}
	if err := os.Chmod(oldPath, readableLogFileMode); err != nil {
		return err
	}
	return os.Rename(oldPath, newPath)
}

//go:build windows

package utils

import "os"

// The process-level mutex in ExecutionLogger serializes Windows writes. The
// production image is Linux and additionally uses flock across rolling Pods.
func lockFile(_ *os.File) error   { return nil }
func unlockFile(_ *os.File) error { return nil }

//go:build windows

package webhook

// Windows does not expose fsync for directory handles through os.File. File
// flushes and atomic rename are still used; Linux production builds fsync the
// parent directory via syncdir_unix.go.
func syncDirectory(string) error { return nil }

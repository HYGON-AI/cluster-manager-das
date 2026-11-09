//go:build linux

package resources

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const maxPrimusBenchReportBytes = 64 * 1024

// readPrimusBenchReportAnchored opens each path segment relative to an
// already-open root directory. O_NOFOLLOW closes the symlink/TOCTOU gap that
// exists between filepath validation and os.ReadFile.
func readPrimusBenchReportAnchored(root string, segments []string) ([]byte, error) {
	rootFD, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("open result root: %w", err)
	}
	current := rootFD
	defer func() { _ = unix.Close(current) }()
	for _, segment := range segments[:len(segments)-1] {
		next, openErr := unix.Openat(current, segment, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if openErr != nil {
			return nil, fmt.Errorf("open result directory: %w", openErr)
		}
		_ = unix.Close(current)
		current = next
	}
	fileFD, err := unix.Openat(current, segments[len(segments)-1], unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("open report: %w", err)
	}
	file := os.NewFile(uintptr(fileFD), "primusbench-report.json")
	if file == nil {
		_ = unix.Close(fileFD)
		return nil, fmt.Errorf("wrap report descriptor")
	}
	defer file.Close()
	var stat unix.Stat_t
	if err = unix.Fstat(fileFD, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, fmt.Errorf("report is not a regular file")
	}
	payload, err := io.ReadAll(io.LimitReader(file, maxPrimusBenchReportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(payload) > maxPrimusBenchReportBytes {
		return nil, errPrimusBenchReportOversize
	}
	return payload, nil
}

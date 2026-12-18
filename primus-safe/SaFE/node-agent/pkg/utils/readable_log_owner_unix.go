//go:build !windows

package utils

import (
	"fmt"
	"os"
	"syscall"
)

func validateReadableLogOwnership(info os.FileInfo, path string, singleLink bool) error {
	value, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot verify readable log ownership: %s", path)
	}
	if int(value.Uid) != os.Geteuid() {
		return fmt.Errorf("readable log path is not owned by the Node Agent uid %d: %s", os.Geteuid(), path)
	}
	if singleLink && value.Nlink != 1 {
		return fmt.Errorf("hard-linked readable log path is unsafe: %s", path)
	}
	return nil
}

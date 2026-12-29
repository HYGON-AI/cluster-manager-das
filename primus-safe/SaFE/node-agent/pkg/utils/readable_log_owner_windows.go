//go:build windows

package utils

import "os"

func validateReadableLogOwnership(_ os.FileInfo, _ string, _ bool) error { return nil }

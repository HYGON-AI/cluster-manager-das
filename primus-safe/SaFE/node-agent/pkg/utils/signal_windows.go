//go:build windows

package utils

import "os/exec"

func exitSignal(_ *exec.ExitError) string { return "" }

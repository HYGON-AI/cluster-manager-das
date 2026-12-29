//go:build windows

package state

import "os"

func syncDirectory(string) error     { return nil }
func lockStateFile(*os.File) error   { return nil }
func unlockStateFile(*os.File) error { return nil }

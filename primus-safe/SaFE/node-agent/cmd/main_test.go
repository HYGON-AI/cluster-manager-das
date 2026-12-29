package main

import "testing"

func TestVersionOutputAdvertisesUTF8WALCompatibility(t *testing.T) {
	want := "version=dev sourceDigest=unknown buildDigest=unknown stateCompatibility=utf8-wal-v1"
	if got := versionOutput(); got != want {
		t.Fatalf("unexpected version capability contract: got=%q want=%q", got, want)
	}
}

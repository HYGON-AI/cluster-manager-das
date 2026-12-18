package displaytime

import (
	"strings"
	"testing"
	"time"
)

func TestShanghaiPreservesInstant(t *testing.T) {
	for _, value := range []string{"2026-11-19T18:06:47.123456789Z", "2026-11-19T10:06:47+08:00", "2026-11-18T18:06:47-08:00"} {
		source, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			t.Fatal(err)
		}
		formatted := Format(source)
		restored, err := time.Parse(time.RFC3339Nano, formatted)
		if err != nil || !source.Equal(restored) || !strings.HasSuffix(formatted, "+08:00") {
			t.Fatalf("changed instant: %s -> %s (%v)", value, formatted, err)
		}
	}
}

func TestDiagnosticTextAndLocators(t *testing.T) {
	input := "last activity 2026-11-19T18:06:47.123456789Z; event 2026-11-19 02:06:47 +0000 UTC; https://example/log?since=2026-11-19T02:06:47Z /logs/job-2026-11-19T02:06:47Z"
	want := "last activity 2026-11-20T02:06:47.123456789+08:00; event 2026-11-19T10:06:47+08:00; https://example/log?since=2026-11-19T02:06:47Z /logs/job-2026-11-19T02:06:47Z"
	if got := Text(input); got != want {
		t.Fatalf("got %q; want %q", got, want)
	}
	if got := Text(want); got != want {
		t.Fatalf("conversion is not idempotent: %q", got)
	}
}

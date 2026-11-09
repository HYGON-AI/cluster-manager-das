package utils

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLimitUTF8BytesDoesNotSplitMultibyteRune(t *testing.T) {
	input := strings.Repeat("\u4e2d", 683)
	got := LimitUTF8Bytes(input, 2048)
	want := strings.Repeat("\u4e2d", 682) + TruncatedSuffix
	if got != want {
		t.Fatalf("unexpected UTF-8 truncation: gotBytes=%d wantBytes=%d", len(got), len(want))
	}
	if !utf8.ValidString(got) {
		t.Fatal("truncated value is not valid UTF-8")
	}
	if len(got) > 2048+len(TruncatedSuffix) {
		t.Fatalf("truncated value exceeded its documented bound: %d", len(got))
	}
	if repeated := LimitUTF8Bytes(got, 2048); repeated != got {
		t.Fatalf("limit is not idempotent: got=%q repeated=%q", got, repeated)
	}
}

func TestNormalizeUTF8MatchesJSONNormalization(t *testing.T) {
	input := "prefix" + string([]byte{0xe4, 0xb8}) + "suffix"
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var roundTripped string
	if err := json.Unmarshal(encoded, &roundTripped); err != nil {
		t.Fatal(err)
	}
	got := NormalizeUTF8(input)
	if got != roundTripped {
		t.Fatalf("normalization differs from encoding/json: got=%q want=%q", got, roundTripped)
	}
	if !utf8.ValidString(got) {
		t.Fatal("normalized value is not valid UTF-8")
	}
}

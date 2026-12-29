package utils

import (
	"strings"
	"unicode/utf8"
)

const TruncatedSuffix = "...[truncated]"

// NormalizeUTF8 replaces each invalid input byte with U+FFFD. This is the
// same normalization performed by encoding/json when it marshals a string,
// but doing it before persistence keeps in-memory and durable identities
// identical.
func NormalizeUTF8(value string) string {
	if utf8.ValidString(value) {
		return value
	}
	var normalized strings.Builder
	normalized.Grow(len(value))
	for len(value) > 0 {
		r, size := utf8.DecodeRuneInString(value)
		if r == utf8.RuneError && size == 1 {
			normalized.WriteRune(utf8.RuneError)
			value = value[1:]
			continue
		}
		normalized.WriteString(value[:size])
		value = value[size:]
	}
	return normalized.String()
}

// TruncateUTF8Bytes returns at most maxBytes of valid UTF-8 without splitting
// a rune. The byte budget applies to the returned value itself.
func TruncateUTF8Bytes(value string, maxBytes int) string {
	value = NormalizeUTF8(value)
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	end := maxBytes
	for end > 0 && !utf8.ValidString(value[:end]) {
		end--
	}
	return value[:end]
}

// LimitUTF8Bytes uses the historical prefix-byte budget and appends the
// standard truncation marker when content is omitted. The result is always
// valid UTF-8 and is bounded by maxBytes+len(TruncatedSuffix).
func LimitUTF8Bytes(value string, maxBytes int) string {
	value = NormalizeUTF8(value)
	if len(value) <= maxBytes && maxBytes >= 0 {
		return value
	}
	// Values produced by this function may exceed the prefix budget only by
	// the suffix. Treat that representation as canonical so repeated sink-side
	// guards do not keep truncating their own marker.
	if strings.HasSuffix(value, TruncatedSuffix) &&
		len(strings.TrimSuffix(value, TruncatedSuffix)) <= maxBytes {
		return value
	}
	return TruncateUTF8Bytes(value, maxBytes) + TruncatedSuffix
}

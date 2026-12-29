// Package displaytime formats human-facing text without changing stored timestamps.
package displaytime

import (
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"
)

const Zone = "Asia/Shanghai"

var shanghai = func() *time.Location {
	location, err := time.LoadLocation(Zone)
	if err != nil {
		panic(err)
	} // tzdata is embedded in this binary.
	return location
}()

func Format(t time.Time) string { return t.In(shanghai).Format(time.RFC3339Nano) }
func Human(t time.Time) string  { return t.In(shanghai).Format("2006-01-02 15:04:05 -07:00") }

var timestamp = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}| [+-]\d{4}(?: [A-Za-z+\d:-]+)?)`)

// Text is for diagnostic prose only. Never use it on source logs or identity fields.
func Text(text string) string {
	matches := timestamp.FindAllStringIndex(text, -1)
	var result strings.Builder
	cursor := 0
	for _, match := range matches {
		start, end := match[0], match[1]
		result.WriteString(text[cursor:start])
		raw := text[start:end]
		// Leave URL/query/path/identifier timestamps intact.
		if start > 0 {
			previous := text[start-1]
			if strings.ContainsRune("/=%?&-_", rune(previous)) || previous >= 'a' && previous <= 'z' || previous >= 'A' && previous <= 'Z' || previous >= '0' && previous <= '9' {
				result.WriteString(raw)
				cursor = end
				continue
			}
		}
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			for _, layout := range []string{"2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02 15:04:05.999999999 -0700", "2006-01-02 15:04:05.999999999Z07:00"} {
				parsed, err = time.Parse(layout, raw)
				if err == nil {
					break
				}
			}
		}
		if err == nil {
			result.WriteString(Format(parsed))
		} else {
			result.WriteString(raw)
		}
		cursor = end
	}
	result.WriteString(text[cursor:])
	return result.String()
}

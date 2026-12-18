package timezone

import "time"

const Name = "Asia/Shanghai"

// Beijing is a fixed UTC+8 location. China does not currently observe
// daylight-saving time, and using a fixed location keeps persisted timestamps
// deterministic even when the container has no host timezone database.
var Beijing = time.FixedZone(Name, 8*60*60)

func Now() time.Time {
	return time.Now().In(Beijing)
}

func InBeijing(value time.Time) time.Time {
	if value.IsZero() {
		return value
	}
	return value.In(Beijing)
}

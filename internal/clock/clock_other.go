//go:build !windows

package clock

import "time"

// Now returns the current time. Off Windows it is time.Now, whose monotonic
// reading already has nanosecond resolution.
func Now() time.Time { return time.Now() }

var info = Info{Source: "runtime", Reason: "time.Now's monotonic clock has nanosecond resolution on this OS"}

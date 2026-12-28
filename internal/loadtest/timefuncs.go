package loadtest

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Time template functions, read when each request is built:
//
//	{{timestamp}}                 Unix seconds now (1767225600)
//	{{timestamp "-1h"}}           with an offset (a Go duration, or Nd / Nw)
//	{{now "iso8601"}}             UTC time as text: iso8601, rfc1123, rfc3339
//	{{now "2006-01-02" "24h"}}    or a Go layout, with an optional offset
//	{{localNow "iso8601"}}        the same in the machine's time zone
//
// They are what .http files' {{$timestamp}}, {{$isoTimestamp}} and
// {{$datetime iso8601}} (and Postman's {{$timestamp}}) import as.

// timeNow is replaced in tests.
var timeNow = time.Now

// timeOffset reads an offset: a Go duration ("-90m", "1h30m"), or a whole
// number of days or weeks ("-3d", "2w"). Empty means none.
func timeOffset(args []string) (time.Duration, error) {
	if len(args) == 0 {
		return 0, nil
	}
	if len(args) > 1 {
		return 0, fmt.Errorf("want at most one offset, such as \"-1h\", got %d arguments", len(args))
	}
	s := strings.TrimSpace(args[0])
	if s == "" {
		return 0, nil
	}
	if n, unit := s[:len(s)-1], s[len(s)-1]; unit == 'd' || unit == 'w' {
		if k, err := strconv.ParseInt(n, 10, 32); err == nil {
			day := 24 * time.Hour
			if unit == 'w' {
				day *= 7
			}
			return time.Duration(k) * day, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("offset %q: want a duration such as \"-1h\", \"30m\" or \"-3d\"", s)
	}
	return d, nil
}

// timeLayout maps the names brench accepts to Go layouts; anything else is
// a Go layout itself (2006-01-02T15:04:05Z07:00).
func timeLayout(name string) string {
	switch strings.ToLower(name) {
	case "iso8601", "iso":
		return "2006-01-02T15:04:05.000Z07:00" // as JavaScript's toISOString in UTC
	case "rfc1123":
		return http.TimeFormat
	case "rfc3339":
		return time.RFC3339
	}
	return name
}

func tmplTimestamp(offset ...string) (int64, error) {
	d, err := timeOffset(offset)
	if err != nil {
		return 0, err
	}
	return timeNow().Add(d).Unix(), nil
}

func tmplNow(layout string, offset ...string) (string, error) {
	d, err := timeOffset(offset)
	if err != nil {
		return "", err
	}
	return timeNow().Add(d).UTC().Format(timeLayout(layout)), nil
}

func tmplLocalNow(layout string, offset ...string) (string, error) {
	d, err := timeOffset(offset)
	if err != nil {
		return "", err
	}
	l := timeLayout(layout)
	if strings.EqualFold(layout, "rfc1123") {
		l = time.RFC1123Z // http.TimeFormat says GMT
	}
	return timeNow().Add(d).Local().Format(l), nil
}

package loadtest

import (
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// A source that ran out within the first second names milliseconds, not
// "0.0 s"; longer runs keep one decimal of seconds.
func TestDataNoteShortRuns(t *testing.T) {
	r := models.DataReport{Rows: 3, Source: "users.csv"}
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{0, "ended as the measured window started"},
		{400 * time.Microsecond, "ended as the measured window started"},
		{42 * time.Millisecond, "ended after 42 ms of the measured window"},
		{999 * time.Millisecond, "ended after 999 ms of the measured window"},
		{12400 * time.Millisecond, "ended after 12.4 s of the measured window"},
	} {
		got := dataNote(r, false, c.d)
		if !strings.Contains(got, c.want) || strings.Contains(got, "0.0 s") {
			t.Errorf("%v: %q, want %q", c.d, got, c.want)
		}
	}
}

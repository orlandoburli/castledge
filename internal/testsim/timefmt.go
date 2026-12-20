package testsim

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parseUPnPTime parses the time formats AVTransport uses for durations and
// seek targets: "H:MM:SS.mmm", "HH:MM:SS", "MM:SS", or a bare number of
// seconds. Renderers are inconsistent about zero-padding and about whether
// milliseconds are present, so all of these are accepted.
func parseUPnPTime(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}

	if secs, err := strconv.ParseFloat(s, 64); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs * float64(time.Second)), true
	}

	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}

	var hours, minutes float64
	var seconds float64
	var err error

	if len(parts) == 3 {
		if hours, err = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err != nil {
			return 0, false
		}
		if minutes, err = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err != nil {
			return 0, false
		}
		seconds, err = strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	} else {
		if minutes, err = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err != nil {
			return 0, false
		}
		seconds, err = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	}
	if err != nil || hours < 0 || minutes < 0 || seconds < 0 {
		return 0, false
	}

	total := hours*float64(time.Hour) + minutes*float64(time.Minute) + seconds*float64(time.Second)
	return time.Duration(total), true
}

// formatUPnPTime renders a duration the way AVTransport expects it back:
// "H:MM:SS.mmm". This is the same shape DIDL-Lite uses for the res duration
// attribute, so a sender can compare the two without normalising.
func formatUPnPTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Truncate(time.Millisecond)

	hours := int(d / time.Hour)
	minutes := int(d % time.Hour / time.Minute)
	seconds := int(d % time.Minute / time.Second)
	millis := int(d % time.Second / time.Millisecond)

	return fmt.Sprintf("%d:%02d:%02d.%03d", hours, minutes, seconds, millis)
}

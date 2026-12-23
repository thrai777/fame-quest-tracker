package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// DaysPerMonth is the assumed length of an in-game month, used to
// turn month/day dates into a day count for deadline alerts.
const DaysPerMonth = 30

// SeedCurrentDate is the author's in-game date in the current
// playthrough, used as the initial value before any data is saved.
const SeedCurrentDate = "7/29"

// GameDate is an in-game calendar date without a year, written as
// "month/day" (e.g. "9/1"). Quest deadlines and the current date
// both use this shape; a deadline earlier than the current date is
// treated as overdue rather than next year's, since quests are
// expected to resolve within the same in-game year.
type GameDate struct {
	Month int
	Day   int
}

// ParseGameDate parses "month/day" with month 1..12 and day
// 1..DaysPerMonth. Leading zeros are accepted.
func ParseGameDate(s string) (GameDate, bool) {
	monthStr, dayStr, found := strings.Cut(s, "/")
	if !found || strings.Contains(dayStr, "/") {
		return GameDate{}, false
	}
	month, err1 := parseDatePart(monthStr)
	day, err2 := parseDatePart(dayStr)
	if err1 != nil || err2 != nil {
		return GameDate{}, false
	}
	if month < 1 || month > 12 || day < 1 || day > DaysPerMonth {
		return GameDate{}, false
	}
	return GameDate{Month: month, Day: day}, true
}

// parseDatePart accepts only plain decimal digits, so inputs like
// "+7", " 7" or "7.0" are rejected instead of normalized.
func parseDatePart(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty date part")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("invalid date part %q", s)
		}
	}
	return strconv.Atoi(s)
}

// String returns the canonical "month/day" form without leading zeros.
func (d GameDate) String() string {
	return fmt.Sprintf("%d/%d", d.Month, d.Day)
}

// Ordinal returns the day-of-year count under the DaysPerMonth
// assumption, for ordering and differences.
func (d GameDate) Ordinal() int {
	return (d.Month-1)*DaysPerMonth + d.Day
}

// DaysUntil returns how many in-game days remain from current to
// deadline: 0 on the deadline day itself, negative when overdue.
func DaysUntil(current, deadline GameDate) int {
	return deadline.Ordinal() - current.Ordinal()
}

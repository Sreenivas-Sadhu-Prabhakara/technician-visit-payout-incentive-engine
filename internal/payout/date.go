package payout

import (
	"fmt"
	"strings"
	"time"
)

// Date is a calendar date written YYYY-MM-DD. It is the date the user says
// something happened (a job closed, a callback came in, a rule took effect),
// kept apart from the moment it was recorded.
type Date string

// ParseDate checks a YYYY-MM-DD date. what names the field in the error.
func ParseDate(raw, what string) (Date, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", fmt.Errorf("%s is blank", what)
	}
	if _, err := time.Parse("2006-01-02", t); err != nil {
		return "", fmt.Errorf("%s %q is not a date written YYYY-MM-DD", what, raw)
	}
	return Date(t), nil
}

func (d Date) time() time.Time {
	t, _ := time.Parse("2006-01-02", string(d))
	return t
}

// Month is the YYYY-MM the date falls in.
func (d Date) Month() string { return string(d)[:7] }

// DaysAfter is how many whole days d comes after earlier (negative if before).
func (d Date) DaysAfter(earlier Date) int {
	return int(d.time().Sub(earlier.time()).Hours() / 24)
}

// ParseMonth checks a YYYY-MM month.
func ParseMonth(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if _, err := time.Parse("2006-01", t); err != nil || len(t) != 7 {
		return "", fmt.Errorf("month %q is not written YYYY-MM", raw)
	}
	return t, nil
}

// FirstDay is the first date of a YYYY-MM month.
func FirstDay(month string) Date { return Date(month + "-01") }

// MonthName renders "2026-11" as "November 2026".
func MonthName(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.Format("January 2006")
}

// Today is now's calendar date in now's own location. It is taken from the
// clock at the moment of each write, never cached.
func Today(now time.Time) Date { return Date(now.Format("2006-01-02")) }

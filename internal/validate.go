package internal

import (
	"regexp"
	"strings"
	"time"
)

// phoneRe matches mainland-China mobile numbers (11 digits starting with 1[3-9]).
// A looser fallback also accepts common landline formats for completeness.
var phoneRe = regexp.MustCompile(`^1[3-9]\d{9}$`)
var landlineRe = regexp.MustCompile(`^0\d{2,3}-?\d{7,8}$`)

func validPhone(phone string) bool {
	if phone == "" {
		return false
	}
	return phoneRe.MatchString(phone) || landlineRe.MatchString(phone)
}

// parseDate parses a YYYY-MM-DD date and returns the time at midnight UTC.
func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

// validDate reports whether s is a real calendar date in YYYY-MM-DD form.
func validDate(s string) bool {
	_, err := parseDate(s)
	return err == nil
}

// datesOverlap reports whether [aIn,aOut) and [bIn,bOut) share any day.
// Checkout day is inclusive of occupancy: a stay 06-01..06-03 occupies the
// 1st, 2nd and 3rd, so two stays overlap when aIn < bOut && bIn < aOut.
func datesOverlap(aIn, aOut, bIn, bOut string) bool {
	return aIn < bOut && bIn < aOut
}

// feedingPlanDateInRange reports whether executionDate falls within the
// reservation's stay [checkIn, checkOut], inclusive on both ends. The checkout
// day is part of the stay (matching room-utilization semantics), so a plan may
// be scheduled on either the check-in or the check-out day. All inputs are
// assumed to be validated YYYY-MM-DD dates; lexicographic compare equals date
// compare for that format.
func feedingPlanDateInRange(executionDate, checkIn, checkOut string) bool {
	return executionDate >= checkIn && executionDate <= checkOut
}

// clampPage normalises pagination parameters into a 1-based page and a size
// bounded to [1,100].
func clampPage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return page, size
}

// offset returns the SQL OFFSET for the given page/size.
func offset(page, size int) int { return (page - 1) * size }

// normStatus normalises an enable/disable status value, defaulting to "active".
func normStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "inactive", "disabled", "0":
		return "inactive"
	default:
		return "active"
	}
}

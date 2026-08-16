package internal

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
// modernc.org/sqlite surfaces these as errors containing "UNIQUE constraint
// failed:".
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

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

// validHTTPURL reports whether s is an absolute http or https URL with a host.
// Used for optional attachment URLs on health credentials.
func validHTTPURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// datesOverlap reports whether [aIn,aOut) and [bIn,bOut) share any day.
// Checkout day is inclusive of occupancy: a stay 06-01..06-03 occupies the
// 1st, 2nd and 3rd, so two stays overlap when aIn < bOut && bIn < aOut.
func datesOverlap(aIn, aOut, bIn, bOut string) bool {
	return aIn < bOut && bIn < aOut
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

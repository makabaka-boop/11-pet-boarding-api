package internal

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
)

// newID returns a 24-char hex identifier suitable for primary keys.
func newID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "000000000000000000000000"
	}
	return hex.EncodeToString(b[:])
}

// ns returns the string value of a nullable column, or "" when NULL.
func ns(v sql.NullString) string {
	if v.Valid {
		return v.String
	}
	return ""
}

// nullIfEmpty returns nil (SQL NULL) for an empty string, otherwise the string.
// Use it for nullable foreign-key columns so empty input inserts NULL instead
// of the empty string (which would violate a foreign-key constraint).
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

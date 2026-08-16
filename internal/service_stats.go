package internal

import "database/sql"

// Statistics

// DayUtilization describes room occupancy for a single day.
type DayUtilization struct {
	Date     string  `json:"date"`
	Occupied int     `json:"occupied"`
	Total    int     `json:"total"`
	Rate     float64 `json:"rate"`
}

// TodayCheckIns returns reservations planned to arrive today (and not cancelled).
func (svc *Service) TodayCheckIns() (*Page, error) {
	return svc.statsByDate(today(), "check_in_date")
}

// TodayCheckOuts returns reservations planned to leave today (and not cancelled).
func (svc *Service) TodayCheckOuts() (*Page, error) {
	return svc.statsByDate(today(), "check_out_date")
}

func (svc *Service) statsByDate(day, col string) (*Page, error) {
	rows, err := svc.db.Query(reservationSelect+` WHERE r.`+col+`=? AND r.status<>? AND r.deleted_at IS NULL ORDER BY r.created_at DESC`, day, StatusCancelled)
	if err != nil {
		return nil, Errf("stats by date: %v", err)
	}
	defer rows.Close()
	items := []*Reservation{}
	for rows.Next() {
		r, err := svc.scanReservation(rows)
		if err != nil {
			return nil, Errf("scan reservation: %v", err)
		}
		items = append(items, r)
	}
	return &Page{Items: items, Total: int64(len(items)), Page: 1, Size: len(items)}, nil
}

// InStorePets returns reservations currently checked in (the pet is in the shop).
func (svc *Service) InStorePets() (*Page, error) {
	rows, err := svc.db.Query(reservationSelect+` WHERE r.status=? AND r.deleted_at IS NULL ORDER BY r.actual_check_in_at DESC`, StatusCheckedIn)
	if err != nil {
		return nil, Errf("in-store: %v", err)
	}
	defer rows.Close()
	items := []*Reservation{}
	for rows.Next() {
		r, err := svc.scanReservation(rows)
		if err != nil {
			return nil, Errf("scan reservation: %v", err)
		}
		items = append(items, r)
	}
	return &Page{Items: items, Total: int64(len(items)), Page: 1, Size: len(items)}, nil
}

// RoomUtilization reports the daily room occupancy for the last `days` days,
// ending today. A room counts as occupied on day D when a reservation with a
// room assigned overlaps D and is not cancelled.
func (svc *Service) RoomUtilization(days int) ([]DayUtilization, error) {
	if days < 1 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	var totalRooms int
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM rooms WHERE deleted_at IS NULL`).Scan(&totalRooms); err != nil {
		return nil, Errf("count rooms: %v", err)
	}
	result := make([]DayUtilization, 0, days)
	for i := days - 1; i >= 0; i-- {
		day := dateDays(-i)
		var occupied int
		err := svc.db.QueryRow(
			`SELECT COUNT(DISTINCT room_id) FROM reservations WHERE room_id IS NOT NULL AND deleted_at IS NULL AND status<>? AND check_in_date <= ? AND check_out_date >= ?`,
			StatusCancelled, day, day).Scan(&occupied)
		if err != nil {
			return nil, Errf("utilization day %s: %v", day, err)
		}
		var rate float64
		if totalRooms > 0 {
			rate = float64(occupied) / float64(totalRooms)
		}
		result = append(result, DayUtilization{Date: day, Occupied: occupied, Total: totalRooms, Rate: rate})
	}
	return result, nil
}

// PingDB verifies the database connection is alive (used by health checks).
func (svc *Service) PingDB() error {
	var v string
	return svc.db.QueryRow(`SELECT sqlite_version()`).Scan(&v)
}

// Compile-time guard keeping the database/sql import used.
var _ = sql.ErrNoRows

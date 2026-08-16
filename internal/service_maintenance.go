package internal

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Room maintenance orders (房位维护单)
//
// A maintenance order reserves a room for a [planned_start, planned_end) window.
// Its lifecycle is: scheduled -> in_progress -> completed (or cancelled). While
// in progress the room is marked "maintenance" and cannot be checked into; on
// completion/cancellation the room is released back to "available" unless another
// maintenance is still in progress for it. Maintenance windows must not overlap
// any confirmed or checked-in reservation for the room.

const maintenanceSelect = `SELECT m.id,m.room_id,m.maintenance_type,m.planned_start,m.planned_end,
m.assignee,m.description,m.status,m.completion_notes,m.created_at,m.updated_at,m.deleted_at,
r.name,r.room_type_id,rt.name
FROM room_maintenance m
LEFT JOIN rooms r ON r.id=m.room_id
LEFT JOIN room_types rt ON rt.id=r.room_type_id`

// CreateMaintenance inserts a new scheduled maintenance order after validating
// the room, the time window and that the window does not overlap any confirmed
// or checked-in reservation for the room.
func (svc *Service) CreateMaintenance(req MaintenanceReq) (*RoomMaintenance, error) {
	if err := validateMaintenance(req, svc); err != nil {
		return nil, err
	}
	mStart, mEnd, err := parseWindow(req.PlannedStart, req.PlannedEnd)
	if err != nil {
		return nil, err
	}
	now := nowTS()
	m := &RoomMaintenance{
		ID: newID(), RoomID: trimAll(req.RoomID), MaintenanceType: trimAll(req.MaintenanceType),
		PlannedStart: trimAll(req.PlannedStart), PlannedEnd: trimAll(req.PlannedEnd),
		Assignee: trimAll(req.Assignee), Description: trimAll(req.Description),
		Status: MaintScheduled, CreatedAt: now, UpdatedAt: now,
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	if err := checkMaintenanceResvOverlap(tx, m.RoomID, mStart, mEnd); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO room_maintenance(id,room_id,maintenance_type,planned_start,planned_end,assignee,description,status,completion_notes,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.RoomID, m.MaintenanceType, m.PlannedStart, m.PlannedEnd, m.Assignee, m.Description, m.Status, "", m.CreatedAt, m.UpdatedAt); err != nil {
		return nil, Errf("create maintenance: %v", err)
	}
	if err := audit(tx, "room_maintenance", m.ID, "create", "status="+m.Status, trimAll(req.Operator)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return m, nil
}

// GetMaintenance returns one active (non-archived) maintenance order.
func (svc *Service) GetMaintenance(id string) (*RoomMaintenance, error) {
	m, err := svc.scanMaintenance(svc.db.QueryRow(maintenanceSelect+` WHERE m.id=? AND m.deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("room_maintenance", id)
	}
	if err != nil {
		return nil, Errf("get maintenance: %v", err)
	}
	return m, nil
}

// MaintenanceFilter holds list query parameters for maintenance orders.
type MaintenanceFilter struct {
	RoomID          string
	Status          string
	MaintenanceType string
	Assignee        string
	Date            string // planned_start date == Date (YYYY-MM-DD)
	Sort            string // created_at:desc (default) | planned_start:asc | planned_start:desc
	Page            int
	Size            int
}

// ListMaintenance returns a page of maintenance orders matching the filter.
func (svc *Service) ListMaintenance(f MaintenanceFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	f.Status = normMaintenanceStatus(f.Status)
	where, args := []string{"m.deleted_at IS NULL"}, []any{}
	if f.RoomID != "" {
		where = append(where, "m.room_id=?")
		args = append(args, f.RoomID)
	}
	if f.Status != "" {
		where = append(where, "m.status=?")
		args = append(args, f.Status)
	}
	if f.MaintenanceType != "" {
		where = append(where, "m.maintenance_type=?")
		args = append(args, f.MaintenanceType)
	}
	if f.Assignee != "" {
		where = append(where, "m.assignee LIKE ?")
		args = append(args, "%"+f.Assignee+"%")
	}
	if f.Date != "" {
		// planned_start is RFC3339; its date portion is the leading YYYY-MM-DD.
		where = append(where, "substr(m.planned_start,1,10)=?")
		args = append(args, f.Date)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM room_maintenance m WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count maintenance: %v", err)
	}
	orderBy := "m.created_at DESC"
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "planned_start:asc":
		orderBy = "m.planned_start ASC"
	case "planned_start:desc":
		orderBy = "m.planned_start DESC"
	case "created_at:asc":
		orderBy = "m.created_at ASC"
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(maintenanceSelect+" WHERE "+w+" ORDER BY "+orderBy+" LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		return nil, Errf("list maintenance: %v", err)
	}
	defer rows.Close()
	items := []*RoomMaintenance{}
	for rows.Next() {
		m, err := svc.scanMaintenance(rows)
		if err != nil {
			return nil, Errf("scan maintenance: %v", err)
		}
		items = append(items, m)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

// UpdateMaintenance modifies the mutable fields of a scheduled maintenance
// order. Orders that are in progress or in a terminal state cannot be edited.
// The new window is re-validated against confirmed/checked-in reservations.
func (svc *Service) UpdateMaintenance(id string, req MaintenanceReq) (*RoomMaintenance, error) {
	cur, err := svc.GetMaintenance(id)
	if err != nil {
		return nil, err
	}
	if cur.Status != MaintScheduled {
		return nil, Conflict(fmt.Sprintf("cannot modify maintenance in status '%s' (only scheduled is editable)", cur.Status))
	}
	if err := validateMaintenance(req, svc); err != nil {
		return nil, err
	}
	mStart, mEnd, err := parseWindow(req.PlannedStart, req.PlannedEnd)
	if err != nil {
		return nil, err
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	if err := checkMaintenanceResvOverlap(tx, trimAll(req.RoomID), mStart, mEnd); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE room_maintenance SET room_id=?,maintenance_type=?,planned_start=?,planned_end=?,assignee=?,description=?,updated_at=? WHERE id=?`,
		trimAll(req.RoomID), trimAll(req.MaintenanceType), trimAll(req.PlannedStart), trimAll(req.PlannedEnd),
		trimAll(req.Assignee), trimAll(req.Description), nowTS(), id); err != nil {
		return nil, Errf("update maintenance: %v", err)
	}
	if err := audit(tx, "room_maintenance", id, "update", "fields updated", trimAll(req.Operator)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return svc.GetMaintenance(id)
}

// maintenanceTransition is the single chokepoint for the start/complete/cancel
// workflow steps: it loads the order, opens a transaction, runs fn (which may
// mutate state and write an audit row), commits on success and re-reads the
// final order.
func (svc *Service) maintenanceTransition(id string, fn func(*RoomMaintenance, *sql.Tx) error) (*RoomMaintenance, error) {
	cur, err := svc.GetMaintenance(id)
	if err != nil {
		return nil, err
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	if err := fn(cur, tx); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return svc.GetMaintenance(id)
}

// StartMaintenance moves a scheduled order to in_progress, marks the room as
// under maintenance and audits the transition. The room's current occupancy and
// overlap with confirmed/checked-in reservations are re-checked in the same
// transaction (a reservation may have changed since the order was scheduled).
func (svc *Service) StartMaintenance(id string, req MaintenanceActionReq) (*RoomMaintenance, error) {
	return svc.maintenanceTransition(id, func(cur *RoomMaintenance, tx *sql.Tx) error {
		if cur.Status != MaintScheduled {
			return Conflict(fmt.Sprintf("cannot start maintenance in status '%s'", cur.Status))
		}
		if err := checkRoomCurrentlyOccupied(tx, cur.RoomID); err != nil {
			return err
		}
		mStart, mEnd, err := parseWindow(cur.PlannedStart, cur.PlannedEnd)
		if err != nil {
			return err
		}
		if err := checkMaintenanceResvOverlap(tx, cur.RoomID, mStart, mEnd); err != nil {
			return err
		}
		now := nowTS()
		if _, err := tx.Exec(`UPDATE room_maintenance SET status=?,updated_at=? WHERE id=?`, MaintInProgress, now, cur.ID); err != nil {
			return Errf("start maintenance: %v", err)
		}
		if _, err := tx.Exec(`UPDATE rooms SET status='maintenance',updated_at=? WHERE id=?`, now, cur.RoomID); err != nil {
			return Errf("set room maintenance: %v", err)
		}
		return audit(tx, "room_maintenance", cur.ID, "start", "scheduled->in_progress", trimAll(req.Operator))
	})
}

// CompleteMaintenance finalises an in-progress order, records completion notes
// and releases the room (unless another maintenance is still in progress).
func (svc *Service) CompleteMaintenance(id string, req MaintenanceCompleteReq) (*RoomMaintenance, error) {
	return svc.maintenanceTransition(id, func(cur *RoomMaintenance, tx *sql.Tx) error {
		if cur.Status != MaintInProgress {
			return Conflict(fmt.Sprintf("cannot complete maintenance in status '%s'", cur.Status))
		}
		now := nowTS()
		if _, err := tx.Exec(`UPDATE room_maintenance SET status=?,completion_notes=?,updated_at=? WHERE id=?`,
			MaintCompleted, trimAll(req.CompletionNotes), now, cur.ID); err != nil {
			return Errf("complete maintenance: %v", err)
		}
		if err := restoreRoomAfterMaintenance(tx, cur.RoomID, cur.ID); err != nil {
			return err
		}
		return audit(tx, "room_maintenance", cur.ID, "complete", "in_progress->completed", trimAll(req.Operator))
	})
}

// CancelMaintenance cancels a scheduled or in-progress order. A terminal order
// cannot be cancelled. Only an in-progress order releases the room (a scheduled
// order never put the room into maintenance).
func (svc *Service) CancelMaintenance(id string, req MaintenanceCancelReq) (*RoomMaintenance, error) {
	return svc.maintenanceTransition(id, func(cur *RoomMaintenance, tx *sql.Tx) error {
		if cur.Status == MaintCompleted || cur.Status == MaintCancelled {
			return Conflict(fmt.Sprintf("cannot cancel maintenance in terminal status '%s'", cur.Status))
		}
		now := nowTS()
		if _, err := tx.Exec(`UPDATE room_maintenance SET status=?,completion_notes=?,updated_at=? WHERE id=?`,
			MaintCancelled, trimAll(req.CompletionNotes), now, cur.ID); err != nil {
			return Errf("cancel maintenance: %v", err)
		}
		if cur.Status == MaintInProgress {
			if err := restoreRoomAfterMaintenance(tx, cur.RoomID, cur.ID); err != nil {
				return err
			}
		}
		return audit(tx, "room_maintenance", cur.ID, "cancel", cur.Status+"->cancelled", trimAll(req.Operator))
	})
}

// restoreRoomAfterMaintenance releases the room back to available, unless another
// maintenance is still in progress for it. Future scheduled maintenance records
// are left untouched, and an occupied room is never clobbered.
func restoreRoomAfterMaintenance(tx *sql.Tx, roomID, excludeID string) error {
	var n int
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM room_maintenance WHERE room_id=? AND id<>? AND status='in_progress' AND deleted_at IS NULL`,
		roomID, excludeID).Scan(&n); err != nil {
		return Errf("count in-progress maintenance: %v", err)
	}
	if n > 0 {
		return nil // another maintenance still active; keep the room in maintenance
	}
	if _, err := tx.Exec(`UPDATE rooms SET status='available',updated_at=? WHERE id=? AND status='maintenance'`, nowTS(), roomID); err != nil {
		return Errf("release room: %v", err)
	}
	return nil
}

// ----- stats -----

// MaintenanceSummary aggregates maintenance counts, including the pending
// (待完成 = scheduled + in_progress) figure and today's figures.
type MaintenanceSummary struct {
	Total        int64 `json:"total"`
	Scheduled    int64 `json:"scheduled"`
	InProgress   int64 `json:"in_progress"`
	Completed    int64 `json:"completed"`
	Cancelled    int64 `json:"cancelled"`
	Pending      int64 `json:"pending"` // scheduled + in_progress
	TodayTotal   int64 `json:"today_total"`
	TodayPending int64 `json:"today_pending"`
}

// TodayMaintenance returns maintenance relevant to today: non-cancelled orders
// whose planned window intersects today, plus any order currently in progress.
func (svc *Service) TodayMaintenance() (*Page, error) {
	dayStart, dayEnd := utcDayWindow()
	rows, err := svc.db.Query(maintenanceSelect+
		` WHERE m.deleted_at IS NULL AND m.status<>?
		AND ((datetime(m.planned_start)<datetime(?) AND datetime(m.planned_end)>datetime(?)) OR m.status=?)
		ORDER BY m.planned_start ASC`,
		MaintCancelled, dayEnd, dayStart, MaintInProgress)
	if err != nil {
		return nil, Errf("today maintenance: %v", err)
	}
	defer rows.Close()
	items := []*RoomMaintenance{}
	for rows.Next() {
		m, err := svc.scanMaintenance(rows)
		if err != nil {
			return nil, Errf("scan maintenance: %v", err)
		}
		items = append(items, m)
	}
	return &Page{Items: items, Total: int64(len(items)), Page: 1, Size: len(items)}, nil
}

// MaintenanceSummary computes aggregate counts for maintenance orders.
func (svc *Service) MaintenanceSummary() (*MaintenanceSummary, error) {
	s := &MaintenanceSummary{}
	rows, err := svc.db.Query(`SELECT status, COUNT(*) FROM room_maintenance WHERE deleted_at IS NULL GROUP BY status`)
	if err != nil {
		return nil, Errf("maintenance summary: %v", err)
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var st string
		var c int64
		if err := rows.Scan(&st, &c); err != nil {
			return nil, Errf("scan maintenance summary: %v", err)
		}
		counts[st] = c
	}
	s.Scheduled = counts[MaintScheduled]
	s.InProgress = counts[MaintInProgress]
	s.Completed = counts[MaintCompleted]
	s.Cancelled = counts[MaintCancelled]
	s.Total = s.Scheduled + s.InProgress + s.Completed + s.Cancelled
	s.Pending = s.Scheduled + s.InProgress
	dayStart, dayEnd := utcDayWindow()
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM room_maintenance WHERE deleted_at IS NULL AND status<>?
		AND ((datetime(planned_start)<datetime(?) AND datetime(planned_end)>datetime(?)) OR status=?)`,
		MaintCancelled, dayEnd, dayStart, MaintInProgress).Scan(&s.TodayTotal); err != nil {
		return nil, Errf("today maintenance count: %v", err)
	}
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM room_maintenance WHERE deleted_at IS NULL AND status IN (?,?)
		AND ((datetime(planned_start)<datetime(?) AND datetime(planned_end)>datetime(?)) OR status=?)`,
		MaintScheduled, MaintInProgress, dayEnd, dayStart, MaintInProgress).Scan(&s.TodayPending); err != nil {
		return nil, Errf("today pending count: %v", err)
	}
	return s, nil
}

// MaintenancePendingCount returns the number of pending (待完成) maintenance
// orders: scheduled plus in progress.
func (svc *Service) MaintenancePendingCount() (int64, error) {
	var n int64
	if err := svc.db.QueryRow(`SELECT COUNT(*) FROM room_maintenance WHERE deleted_at IS NULL AND status IN (?,?)`,
		MaintScheduled, MaintInProgress).Scan(&n); err != nil {
		return 0, Errf("pending maintenance count: %v", err)
	}
	return n, nil
}

// ----- validation & overlap helpers -----

func utcDayWindow() (string, string) {
	start, _ := time.Parse("2006-01-02", today())
	return start.Format(time.RFC3339), start.AddDate(0, 0, 1).Format(time.RFC3339)
}

// checkRoomCurrentlyOccupied prevents an early maintenance start from replacing
// the state of a room that still has a pet checked in.
func checkRoomCurrentlyOccupied(tx dbExec, roomID string) error {
	var roomStatus string
	err := tx.QueryRow(`SELECT status FROM rooms WHERE id=? AND deleted_at IS NULL`, roomID).Scan(&roomStatus)
	if err == sql.ErrNoRows {
		return NotFound("room", roomID)
	}
	if err != nil {
		return Errf("lookup room occupancy: %v", err)
	}
	if roomStatus == "occupied" {
		return Conflict("cannot start maintenance while room is occupied: " + roomID)
	}
	var checkedIn int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM reservations
		WHERE room_id=? AND status=? AND deleted_at IS NULL`, roomID, StatusCheckedIn).Scan(&checkedIn); err != nil {
		return Errf("check room occupancy: %v", err)
	}
	if checkedIn > 0 {
		return Conflict("cannot start maintenance while a pet is checked in to room: " + roomID)
	}
	return nil
}

func validateMaintenance(req MaintenanceReq, svc *Service) error {
	var fe []FieldError
	if trimAll(req.RoomID) == "" {
		fe = append(fe, FieldError{"room_id", "room_id is required"})
	}
	t := trimAll(req.MaintenanceType)
	if !validMaintenanceType(t) {
		fe = append(fe, FieldError{"maintenance_type", "maintenance_type must be one of cleaning,disinfection,repair"})
	}
	ps, pe := trimAll(req.PlannedStart), trimAll(req.PlannedEnd)
	if ps == "" {
		fe = append(fe, FieldError{"planned_start", "planned_start is required"})
	} else if _, err := time.Parse(time.RFC3339, ps); err != nil {
		fe = append(fe, FieldError{"planned_start", "planned_start must be RFC3339, e.g. 2026-08-16T08:00:00Z"})
	}
	if pe == "" {
		fe = append(fe, FieldError{"planned_end", "planned_end is required"})
	} else if _, err := time.Parse(time.RFC3339, pe); err != nil {
		fe = append(fe, FieldError{"planned_end", "planned_end must be RFC3339, e.g. 2026-08-16T10:00:00Z"})
	}
	if ps != "" && pe != "" {
		s, e1 := time.Parse(time.RFC3339, ps)
		e, e2 := time.Parse(time.RFC3339, pe)
		if e1 == nil && e2 == nil && !e.After(s) {
			fe = append(fe, FieldError{"planned_end", "planned_end must be later than planned_start"})
		}
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	// Room must exist and not be archived.
	var rmRT string
	var del sql.NullString
	err := svc.db.QueryRow(`SELECT room_type_id,deleted_at FROM rooms WHERE id=?`, trimAll(req.RoomID)).Scan(&rmRT, &del)
	if err == sql.ErrNoRows {
		return BadRequest("room does not exist: " + trimAll(req.RoomID))
	}
	if err != nil {
		return Errf("lookup room: %v", err)
	}
	if del.Valid {
		return Conflict("room is archived: " + trimAll(req.RoomID))
	}
	return nil
}

// parseWindow parses the RFC3339 start/end of a maintenance window.
func parseWindow(start, end string) (time.Time, time.Time, error) {
	s, err := time.Parse(time.RFC3339, trimAll(start))
	if err != nil {
		return time.Time{}, time.Time{}, BadRequest("planned_start must be RFC3339")
	}
	e, err := time.Parse(time.RFC3339, trimAll(end))
	if err != nil {
		return time.Time{}, time.Time{}, BadRequest("planned_end must be RFC3339")
	}
	return s.UTC(), e.UTC(), nil
}

// reservationInterval converts a reservation's [checkInDate, checkOutDate] into a
// half-open [start, end) UTC interval. Checkout day is the departure day and is
// exclusive (the room is free that day), matching the reservation-vs-reservation
// overlap semantics: a stay 09-01..09-05 occupies 09-01 through the night before
// 09-05 and is vacated on 09-05, so the interval is [09-01T00:00, 09-05T00:00).
func reservationInterval(checkInDate, checkOutDate string) (time.Time, time.Time, error) {
	start, err := time.Parse("2006-01-02", checkInDate)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, err := time.Parse("2006-01-02", checkOutDate)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return start.UTC(), end.UTC(), nil
}

// checkMaintenanceResvOverlap ensures a maintenance window [mStart, mEnd) does not
// overlap any confirmed or checked-in reservation occupying the room. Run inside
// the calling transaction so the check is consistent with the write.
func checkMaintenanceResvOverlap(tx dbExec, roomID string, mStart, mEnd time.Time) error {
	rows, err := tx.Query(
		`SELECT check_in_date, check_out_date FROM reservations
		 WHERE room_id=? AND deleted_at IS NULL AND status IN ('confirmed','checked_in')`, roomID)
	if err != nil {
		return Errf("maintenance-reservation overlap check: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ci, co string
		if err := rows.Scan(&ci, &co); err != nil {
			return Errf("scan reservation dates: %v", err)
		}
		rStart, rEnd, err := reservationInterval(ci, co)
		if err != nil {
			return Errf("parse reservation dates: %v", err)
		}
		if mStart.Before(rEnd) && rStart.Before(mEnd) {
			return Conflict("maintenance window overlaps a confirmed or checked-in reservation for this room")
		}
	}
	return nil
}

// checkReservationMaintenanceOverlap prevents assigning or confirming a room
// whose stay intersects a scheduled or in-progress maintenance window.
func checkReservationMaintenanceOverlap(tx dbExec, roomID, checkInDate, checkOutDate string) error {
	rStart, rEnd, err := reservationInterval(checkInDate, checkOutDate)
	if err != nil {
		return Errf("parse reservation dates: %v", err)
	}
	rows, err := tx.Query(`SELECT planned_start,planned_end FROM room_maintenance
WHERE room_id=? AND deleted_at IS NULL AND status IN ('scheduled','in_progress')`, roomID)
	if err != nil {
		return Errf("reservation-maintenance overlap check: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var start, end string
		if err := rows.Scan(&start, &end); err != nil {
			return Errf("scan maintenance dates: %v", err)
		}
		mStart, mEnd, err := parseWindow(start, end)
		if err != nil {
			return err
		}
		if rStart.Before(mEnd) && mStart.Before(rEnd) {
			return Conflict("reservation stay overlaps scheduled or in-progress maintenance for this room")
		}
	}
	return rows.Err()
}

func (svc *Service) scanMaintenance(r scanner) (*RoomMaintenance, error) {
	m := &RoomMaintenance{}
	var assignee, desc, notes, del sql.NullString
	var roomName, rtID, rtName sql.NullString
	err := r.Scan(&m.ID, &m.RoomID, &m.MaintenanceType, &m.PlannedStart, &m.PlannedEnd,
		&assignee, &desc, &m.Status, &notes, &m.CreatedAt, &m.UpdatedAt, &del,
		&roomName, &rtID, &rtName)
	m.Assignee = ns(assignee)
	m.Description = ns(desc)
	m.CompletionNotes = ns(notes)
	m.DeletedAt = ns(del)
	m.RoomName = ns(roomName)
	m.RoomTypeID = ns(rtID)
	m.RoomTypeName = ns(rtName)
	return m, err
}

// normMaintenanceStatus normalises a maintenance status filter value, returning
// "" for anything unrecognised so that an invalid filter is simply ignored.
func normMaintenanceStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "scheduled":
		return MaintScheduled
	case "in_progress":
		return MaintInProgress
	case "completed":
		return MaintCompleted
	case "cancelled":
		return MaintCancelled
	default:
		return ""
	}
}

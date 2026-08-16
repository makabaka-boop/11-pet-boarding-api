package internal

import (
	"database/sql"
	"fmt"
	"strings"
)

// Reservations

func (svc *Service) CreateReservation(req ReservationReq) (*Reservation, error) {
	if err := validateReservation(req, svc, ""); err != nil {
		return nil, err
	}
	now := nowTS()
	r := &Reservation{
		ID: newID(), CustomerID: trimAll(req.CustomerID), PetID: trimAll(req.PetID),
		RoomTypeID: trimAll(req.RoomTypeID), RoomID: trimAll(req.RoomID),
		CheckInDate: trimAll(req.CheckInDate), CheckOutDate: trimAll(req.CheckOutDate),
		Status: StatusPending, Notes: trimAll(req.Notes), Operator: trimAll(req.Operator),
		CreatedAt: now, UpdatedAt: now,
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	// Check credentials after opening the write transaction so a concurrent void
	// cannot be committed between compliance validation and reservation creation.
	ok, detail := petHealthCompliance(tx, r.PetID, r.CheckInDate)
	if !ok {
		_ = tx.Rollback()
		svc.auditHealthCheck(r.ID, detail, false, r.Operator)
		return nil, Conflict(detail)
	}
	// Re-check pet overlap inside the transaction to avoid races.
	if err := checkPetOverlap(tx, r.PetID, r.CheckInDate, r.CheckOutDate, r.ID); err != nil {
		return nil, err
	}
	if r.RoomID != "" {
		if err := checkRoomOverlap(tx, r.RoomID, r.CheckInDate, r.CheckOutDate, r.ID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO reservations(id,customer_id,pet_id,room_type_id,room_id,check_in_date,check_out_date,status,notes,operator,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.CustomerID, r.PetID, r.RoomTypeID, nullIfEmpty(r.RoomID), r.CheckInDate, r.CheckOutDate, r.Status, r.Notes, r.Operator, r.CreatedAt, r.UpdatedAt); err != nil {
		return nil, Errf("create reservation: %v", err)
	}
	if err := audit(tx, "reservation", r.ID, "create", "status="+r.Status, r.Operator); err != nil {
		return nil, err
	}
	if err := audit(tx, "reservation", r.ID, "health_check_passed", detail, r.Operator); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return r, nil
}

func (svc *Service) GetReservation(id string) (*Reservation, error) {
	r, err := svc.scanReservation(svc.db.QueryRow(reservationSelect+` WHERE r.id=? AND r.deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("reservation", id)
	}
	if err != nil {
		return nil, Errf("get reservation: %v", err)
	}
	return r, nil
}

const reservationSelect = `SELECT r.id,r.customer_id,r.pet_id,r.room_type_id,r.room_id,r.check_in_date,r.check_out_date,
r.actual_check_in_at,r.actual_check_out_at,r.status,r.cancel_reason,r.health_notes,r.handler,r.notes,r.operator,
r.created_at,r.updated_at,c.name,p.name,rt.name,rm.name
FROM reservations r
LEFT JOIN customers c ON c.id=r.customer_id
LEFT JOIN pets p ON p.id=r.pet_id
LEFT JOIN room_types rt ON rt.id=r.room_type_id
LEFT JOIN rooms rm ON rm.id=r.room_id`

type ReservationFilter struct {
	CustomerID  string
	PetID       string
	CheckInDate string
	Status      string
	RoomTypeID  string
	Sort        string // created_at:asc / created_at:desc (default desc)
	Page        int
	Size        int
}

func (svc *Service) ListReservations(f ReservationFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	where, args := []string{"r.deleted_at IS NULL"}, []any{}
	if f.CustomerID != "" {
		where = append(where, "r.customer_id=?")
		args = append(args, f.CustomerID)
	}
	if f.PetID != "" {
		where = append(where, "r.pet_id=?")
		args = append(args, f.PetID)
	}
	if f.CheckInDate != "" {
		where = append(where, "r.check_in_date=?")
		args = append(args, f.CheckInDate)
	}
	if f.Status != "" {
		where = append(where, "r.status=?")
		args = append(args, f.Status)
	}
	if f.RoomTypeID != "" {
		where = append(where, "r.room_type_id=?")
		args = append(args, f.RoomTypeID)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM reservations r WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count reservations: %v", err)
	}
	orderBy := "r.created_at DESC"
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "created_at:asc", "asc":
		orderBy = "r.created_at ASC"
	case "created_at:desc", "desc":
		orderBy = "r.created_at DESC"
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(reservationSelect+" WHERE "+w+" ORDER BY "+orderBy+" LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		return nil, Errf("list reservations: %v", err)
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
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

// UpdateReservation allows editing mutable fields of a non-terminal reservation.
// Already checked-out or cancelled reservations cannot be modified.
func (svc *Service) UpdateReservation(id string, req ReservationReq) (*Reservation, error) {
	cur, err := svc.GetReservation(id)
	if err != nil {
		return nil, err
	}
	if cur.Status == StatusCheckedOut || cur.Status == StatusCancelled {
		return nil, Conflict("reservation is terminal and cannot be modified")
	}
	// Build the effective request, allowing partial updates.
	eff := req
	if eff.CustomerID == "" {
		eff.CustomerID = cur.CustomerID
	}
	if eff.PetID == "" {
		eff.PetID = cur.PetID
	}
	if eff.RoomTypeID == "" {
		eff.RoomTypeID = cur.RoomTypeID
	}
	if eff.CheckInDate == "" {
		eff.CheckInDate = cur.CheckInDate
	}
	if eff.CheckOutDate == "" {
		eff.CheckOutDate = cur.CheckOutDate
	}
	if eff.RoomID == "" && cur.Status != StatusPending {
		eff.RoomID = cur.RoomID
	}
	if eff.Operator == "" {
		eff.Operator = cur.Operator
	}
	if err := validateReservation(eff, svc, id); err != nil {
		return nil, err
	}
	return svc.commitReservationTx(id, eff, "update", "fields updated")
}

// commitReservationTx runs the shared update + overlap-check + audit + commit
// sequence used by both create-style updates and full edits.
func (svc *Service) commitReservationTx(id string, eff ReservationReq, action, details string) (*Reservation, error) {
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	if err := checkPetOverlap(tx, eff.PetID, eff.CheckInDate, eff.CheckOutDate, id); err != nil {
		return nil, err
	}
	if eff.RoomID != "" {
		if err := checkRoomOverlap(tx, eff.RoomID, eff.CheckInDate, eff.CheckOutDate, id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`UPDATE reservations SET customer_id=?,pet_id=?,room_type_id=?,room_id=?,check_in_date=?,check_out_date=?,notes=?,updated_at=? WHERE id=?`,
		eff.CustomerID, eff.PetID, eff.RoomTypeID, nullIfEmpty(eff.RoomID), eff.CheckInDate, eff.CheckOutDate, eff.Notes, nowTS(), id); err != nil {
		return nil, Errf("update reservation: %v", err)
	}
	if err := audit(tx, "reservation", id, action, details, eff.Operator); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return svc.GetReservation(id)
}

func (svc *Service) ArchiveReservation(id string) error {
	res, err := svc.db.Exec(`UPDATE reservations SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, nowTS(), nowTS(), id)
	if err != nil {
		return Errf("archive reservation: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("reservation", id)
	}
	return nil
}

// ----- Workflow: confirm / check-in / check-out / cancel -----

// transitionTx loads the reservation, opens a transaction, runs fn (which may
// mutate state and write an audit row), commits on success and re-reads the
// final reservation. It is the single chokepoint guaranteeing every workflow
// step operates on a live reservation inside one atomic transaction.
func (svc *Service) transitionTx(id string, fn func(*Reservation, *sql.Tx) error) (*Reservation, error) {
	cur, err := svc.GetReservation(id)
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
	return svc.GetReservation(id)
}

// ConfirmReservation moves a reservation from pending to confirmed. The pet's
// health credential compliance is re-checked on the check-in day in the same
// transaction as the status transition.
func (svc *Service) ConfirmReservation(id string, req ConfirmReq) (*Reservation, error) {
	var failedDetail string
	result, err := svc.transitionTx(id, func(cur *Reservation, tx *sql.Tx) error {
		if cur.Status != StatusPending {
			return Conflict(fmt.Sprintf("cannot confirm reservation in status '%s'", cur.Status))
		}
		ok, detail := petHealthCompliance(tx, cur.PetID, cur.CheckInDate)
		if !ok {
			failedDetail = detail
			return Conflict(detail)
		}
		if err := checkPetOverlap(tx, cur.PetID, cur.CheckInDate, cur.CheckOutDate, cur.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE reservations SET status=?,updated_at=? WHERE id=?`, StatusConfirmed, nowTS(), cur.ID); err != nil {
			return Errf("confirm: %v", err)
		}
		if err := audit(tx, "reservation", cur.ID, "confirm", "pending->confirmed", req.Operator); err != nil {
			return err
		}
		return audit(tx, "reservation", cur.ID, "health_check_passed", detail, req.Operator)
	})
	if failedDetail != "" {
		svc.auditHealthCheck(id, failedDetail, false, req.Operator)
	}
	return result, err
}

// CheckInReservation records the actual check-in time, assigned room and handler.
// The room is verified available for the whole stay and marked occupied.
func (svc *Service) CheckInReservation(id string, req CheckInReq) (*Reservation, error) {
	return svc.transitionTx(id, func(cur *Reservation, tx *sql.Tx) error {
		if cur.Status != StatusConfirmed && cur.Status != StatusPending {
			return Conflict(fmt.Sprintf("cannot check in reservation in status '%s'", cur.Status))
		}
		roomID := trimAll(req.RoomID)
		if roomID == "" {
			roomID = cur.RoomID
		}
		if roomID == "" {
			return BadRequest("room_id is required to check in")
		}
		if trimAll(req.Handler) == "" {
			return BadRequest("handler is required to check in")
		}
		var rtID, rStatus string
		var del sql.NullString
		err := tx.QueryRow(`SELECT room_type_id,status,deleted_at FROM rooms WHERE id=?`, roomID).Scan(&rtID, &rStatus, &del)
		if err == sql.ErrNoRows {
			return NotFound("room", roomID)
		}
		if err != nil {
			return Errf("lookup room: %v", err)
		}
		if del.Valid {
			return Conflict("room is archived: " + roomID)
		}
		if rtID != cur.RoomTypeID {
			return Conflict("room does not belong to the reserved room type")
		}
		if rStatus == "maintenance" {
			return Conflict("room is under maintenance: " + roomID)
		}
		if err := checkRoomOverlap(tx, roomID, cur.CheckInDate, cur.CheckOutDate, cur.ID); err != nil {
			return err
		}
		now := nowTS()
		if _, err := tx.Exec(`UPDATE reservations SET status=?,room_id=?,actual_check_in_at=?,handler=?,updated_at=? WHERE id=?`,
			StatusCheckedIn, roomID, now, trimAll(req.Handler), now, cur.ID); err != nil {
			return Errf("check in: %v", err)
		}
		if _, err := tx.Exec(`UPDATE rooms SET status='occupied',updated_at=? WHERE id=?`, now, roomID); err != nil {
			return Errf("occupy room: %v", err)
		}
		return audit(tx, "reservation", cur.ID, "check_in", "room="+roomID+" handler="+trimAll(req.Handler), req.Operator)
	})
}

// CheckOutReservation finalises the stay: actual check-out time and health
// notes are required, the room is released and the status becomes terminal.
func (svc *Service) CheckOutReservation(id string, req CheckOutReq) (*Reservation, error) {
	return svc.transitionTx(id, func(cur *Reservation, tx *sql.Tx) error {
		if cur.Status != StatusCheckedIn {
			return Conflict(fmt.Sprintf("cannot check out reservation in status '%s'", cur.Status))
		}
		if trimAll(req.HealthNotes) == "" {
			return BadRequest("health_notes are required before check-out")
		}
		now := nowTS()
		if _, err := tx.Exec(`UPDATE reservations SET status=?,actual_check_out_at=?,health_notes=?,updated_at=? WHERE id=?`,
			StatusCheckedOut, now, trimAll(req.HealthNotes), now, cur.ID); err != nil {
			return Errf("check out: %v", err)
		}
		if cur.RoomID != "" {
			if _, err := tx.Exec(`UPDATE rooms SET status='available',updated_at=? WHERE id=?`, now, cur.RoomID); err != nil {
				return Errf("release room: %v", err)
			}
		}
		return audit(tx, "reservation", cur.ID, "check_out", "health_notes updated", req.Operator)
	})
}

// CancelReservation cancels a reservation; a reason is mandatory. A checked-in
// reservation can still be cancelled (early departure) and its room released.
func (svc *Service) CancelReservation(id string, req CancelReq) (*Reservation, error) {
	return svc.transitionTx(id, func(cur *Reservation, tx *sql.Tx) error {
		if cur.Status == StatusCheckedOut {
			return Conflict("cannot cancel an already checked-out reservation")
		}
		if trimAll(req.Reason) == "" {
			return BadRequest("cancel reason is required")
		}
		now := nowTS()
		if _, err := tx.Exec(`UPDATE reservations SET status=?,cancel_reason=?,updated_at=? WHERE id=?`,
			StatusCancelled, trimAll(req.Reason), now, cur.ID); err != nil {
			return Errf("cancel: %v", err)
		}
		if cur.Status == StatusCheckedIn && cur.RoomID != "" {
			if _, err := tx.Exec(`UPDATE rooms SET status='available',updated_at=? WHERE id=?`, now, cur.RoomID); err != nil {
				return Errf("release room: %v", err)
			}
		}
		return audit(tx, "reservation", cur.ID, "cancel", "reason="+trimAll(req.Reason), req.Operator)
	})
}

// ----- validation & overlap checks -----

func validateReservation(req ReservationReq, svc *Service, excludeID string) error {
	var fe []FieldError
	if trimAll(req.CustomerID) == "" {
		fe = append(fe, FieldError{"customer_id", "customer_id is required"})
	}
	if trimAll(req.PetID) == "" {
		fe = append(fe, FieldError{"pet_id", "pet_id is required"})
	}
	if trimAll(req.RoomTypeID) == "" {
		fe = append(fe, FieldError{"room_type_id", "room_type_id is required"})
	}
	in, out := trimAll(req.CheckInDate), trimAll(req.CheckOutDate)
	if in == "" {
		fe = append(fe, FieldError{"check_in_date", "check_in_date is required"})
	}
	if out == "" {
		fe = append(fe, FieldError{"check_out_date", "check_out_date is required"})
	}
	if in != "" && out != "" {
		if !validDate(in) {
			fe = append(fe, FieldError{"check_in_date", "check_in_date must be YYYY-MM-DD"})
		}
		if !validDate(out) {
			fe = append(fe, FieldError{"check_out_date", "check_out_date must be YYYY-MM-DD"})
		}
		if validDate(in) && validDate(out) && out <= in {
			fe = append(fe, FieldError{"check_out_date", "check_out_date must be later than check_in_date"})
		}
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	// Customer must be enabled.
	var cStatus string
	var cDel sql.NullString
	err := svc.db.QueryRow(`SELECT status,deleted_at FROM customers WHERE id=?`, trimAll(req.CustomerID)).Scan(&cStatus, &cDel)
	if err == sql.ErrNoRows {
		return BadRequest("customer does not exist: " + trimAll(req.CustomerID))
	}
	if err != nil {
		return Errf("lookup customer: %v", err)
	}
	if cDel.Valid || cStatus != "active" {
		return Conflict("customer is not enabled: " + trimAll(req.CustomerID))
	}
	// Pet must be enabled and belong to the customer.
	var pCustomer, pStatus string
	var pDel sql.NullString
	err = svc.db.QueryRow(`SELECT customer_id,status,deleted_at FROM pets WHERE id=?`, trimAll(req.PetID)).Scan(&pCustomer, &pStatus, &pDel)
	if err == sql.ErrNoRows {
		return BadRequest("pet does not exist: " + trimAll(req.PetID))
	}
	if err != nil {
		return Errf("lookup pet: %v", err)
	}
	if pDel.Valid || pStatus != "active" {
		return Conflict("pet is not enabled: " + trimAll(req.PetID))
	}
	if pCustomer != trimAll(req.CustomerID) {
		return Conflict("pet does not belong to the given customer")
	}
	// Pet name & breed must be valid (non-empty) – enforced at the model level;
	// here we additionally re-check the contact phone of the customer.
	var phone string
	_ = svc.db.QueryRow(`SELECT phone FROM customers WHERE id=?`, trimAll(req.CustomerID)).Scan(&phone)
	if !validPhone(phone) {
		return Conflict("customer contact phone is invalid: " + phone)
	}
	// Room type must exist and be active.
	var rtDel sql.NullString
	err = svc.db.QueryRow(`SELECT deleted_at FROM room_types WHERE id=?`, trimAll(req.RoomTypeID)).Scan(&rtDel)
	if err == sql.ErrNoRows {
		return BadRequest("room type does not exist: " + trimAll(req.RoomTypeID))
	}
	if err != nil {
		return Errf("lookup room type: %v", err)
	}
	if rtDel.Valid {
		return Conflict("room type is archived: " + trimAll(req.RoomTypeID))
	}
	// Optional room must belong to the room type.
	if rid := trimAll(req.RoomID); rid != "" {
		var rmRT string
		var rmDel sql.NullString
		err := svc.db.QueryRow(`SELECT room_type_id,deleted_at FROM rooms WHERE id=?`, rid).Scan(&rmRT, &rmDel)
		if err == sql.ErrNoRows {
			return BadRequest("room does not exist: " + rid)
		}
		if err != nil {
			return Errf("lookup room: %v", err)
		}
		if rmDel.Valid {
			return Conflict("room is archived: " + rid)
		}
		if rmRT != trimAll(req.RoomTypeID) {
			return Conflict("room does not belong to the given room type")
		}
	}
	return nil
}

// checkPetOverlap ensures a pet has no other pending/confirmed reservation
// whose stay overlaps [in,out). Run inside the calling transaction.
func checkPetOverlap(tx *sql.Tx, petID, in, out, excludeID string) error {
	var n int
	q := `SELECT COUNT(*) FROM reservations WHERE pet_id=? AND deleted_at IS NULL AND status IN ('pending','confirmed') AND check_in_date < ? AND check_out_date > ?`
	args := []any{petID, out, in}
	if excludeID != "" {
		q += ` AND id <> ?`
		args = append(args, excludeID)
	}
	if err := tx.QueryRow(q, args...).Scan(&n); err != nil {
		return Errf("pet overlap check: %v", err)
	}
	if n > 0 {
		return Conflict("pet already has a pending or confirmed reservation overlapping these dates")
	}
	return nil
}

// checkRoomOverlap ensures no other reservation occupies the room during the
// stay. Pending, confirmed and checked-in reservations all reserve the room.
func checkRoomOverlap(tx *sql.Tx, roomID, in, out, excludeID string) error {
	var n int
	q := `SELECT COUNT(*) FROM reservations WHERE room_id=? AND deleted_at IS NULL AND status IN ('pending','confirmed','checked_in') AND check_in_date < ? AND check_out_date > ?`
	args := []any{roomID, out, in}
	if excludeID != "" {
		q += ` AND id <> ?`
		args = append(args, excludeID)
	}
	if err := tx.QueryRow(q, args...).Scan(&n); err != nil {
		return Errf("room overlap check: %v", err)
	}
	if n > 0 {
		return Conflict("room is already booked for part of the requested dates")
	}
	return nil
}

func (svc *Service) scanReservation(r scanner) (*Reservation, error) {
	rv := &Reservation{}
	var roomID, aIn, aOut, cancel, health, handler, notes, op sql.NullString
	var cName, pName, rtName, rmName sql.NullString
	err := r.Scan(&rv.ID, &rv.CustomerID, &rv.PetID, &rv.RoomTypeID, &roomID, &rv.CheckInDate, &rv.CheckOutDate,
		&aIn, &aOut, &rv.Status, &cancel, &health, &handler, &notes, &op, &rv.CreatedAt, &rv.UpdatedAt,
		&cName, &pName, &rtName, &rmName)
	rv.RoomID = ns(roomID)
	rv.ActualCheckInAt = ns(aIn)
	rv.ActualCheckOutAt = ns(aOut)
	rv.CancelReason = ns(cancel)
	rv.HealthNotes = ns(health)
	rv.Handler = ns(handler)
	rv.Notes = ns(notes)
	rv.Operator = ns(op)
	rv.CustomerName = ns(cName)
	rv.PetName = ns(pName)
	rv.RoomTypeName = ns(rtName)
	rv.RoomName = ns(rmName)
	return rv, err
}

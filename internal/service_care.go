package internal

import (
	"database/sql"
	"strings"
	"time"
)

// Care records

func (svc *Service) CreateCareRecord(reservationID string, req CareRecordReq) (*CareRecord, error) {
	cur, err := svc.GetReservation(reservationID)
	if err != nil {
		return nil, err
	}
	// Care can be recorded against a confirmed or checked-in reservation.
	if cur.Status != StatusConfirmed && cur.Status != StatusCheckedIn {
		return nil, Conflict("care records require a confirmed or checked-in reservation")
	}
	var fe []FieldError
	t := trimAll(req.Type)
	if !validCareType(t) {
		fe = append(fe, FieldError{"type", "type must be one of feeding,cleaning,medication,observation"})
	}
	if trimAll(req.RecordedBy) == "" {
		fe = append(fe, FieldError{"recorded_by", "recorded_by is required"})
	}
	recAt := trimAll(req.RecordedAt)
	if recAt == "" {
		fe = append(fe, FieldError{"recorded_at", "recorded_at is required"})
	} else {
		// Recorded time must not be later than the current time.
		rt, perr := time.Parse(time.RFC3339, recAt)
		if perr != nil {
			fe = append(fe, FieldError{"recorded_at", "recorded_at must be RFC3339, e.g. 2026-08-16T08:00:00Z"})
		} else if rt.After(time.Now().UTC().Add(time.Minute)) {
			fe = append(fe, FieldError{"recorded_at", "recorded_at must not be later than the current time"})
		}
	}
	// Medication type requires non-empty content.
	if t == CareMedication && trimAll(req.Content) == "" {
		fe = append(fe, FieldError{"content", "content is required when type is medication"})
	}
	if len(fe) > 0 {
		return nil, ValidationError(fe)
	}
	now := nowTS()
	cr := &CareRecord{
		ID: newID(), ReservationID: reservationID, PetID: cur.PetID, Type: t,
		Content: trimAll(req.Content), RecordedBy: trimAll(req.RecordedBy), RecordedAt: recAt,
		CreatedAt: now, UpdatedAt: now,
	}
	_, err = svc.db.Exec(`INSERT INTO care_records(id,reservation_id,pet_id,type,content,recorded_by,recorded_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		cr.ID, cr.ReservationID, cr.PetID, cr.Type, cr.Content, cr.RecordedBy, cr.RecordedAt, cr.CreatedAt, cr.UpdatedAt)
	if err != nil {
		return nil, Errf("create care record: %v", err)
	}
	return cr, nil
}

func (svc *Service) GetCareRecord(id string) (*CareRecord, error) {
	cr, err := svc.scanCare(svc.db.QueryRow(
		`SELECT id,reservation_id,pet_id,type,content,recorded_by,recorded_at,created_at,updated_at,deleted_at FROM care_records WHERE id=? AND deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("care_record", id)
	}
	if err != nil {
		return nil, Errf("get care record: %v", err)
	}
	return cr, nil
}

func (svc *Service) ListCareRecords(reservationID string) ([]*CareRecord, error) {
	rows, err := svc.db.Query(
		`SELECT id,reservation_id,pet_id,type,content,recorded_by,recorded_at,created_at,updated_at,deleted_at FROM care_records WHERE reservation_id=? AND deleted_at IS NULL ORDER BY recorded_at ASC`, reservationID)
	if err != nil {
		return nil, Errf("list care records: %v", err)
	}
	defer rows.Close()
	items := []*CareRecord{}
	for rows.Next() {
		cr, err := svc.scanCare(rows)
		if err != nil {
			return nil, Errf("scan care record: %v", err)
		}
		items = append(items, cr)
	}
	return items, nil
}

func (svc *Service) ArchiveCareRecord(id string) error {
	res, err := svc.db.Exec(`UPDATE care_records SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, nowTS(), nowTS(), id)
	if err != nil {
		return Errf("archive care record: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("care_record", id)
	}
	return nil
}

// ListAuditLogs returns recent audit log entries, newest first.
func (svc *Service) ListAuditLogs(entityType, entityID string, page, size int) (*Page, error) {
	page, size = clampPage(page, size)
	where, args := []string{"1=1"}, []any{}
	if entityType != "" {
		where = append(where, "entity_type=?")
		args = append(args, entityType)
	}
	if entityID != "" {
		where = append(where, "entity_id=?")
		args = append(args, entityID)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM audit_logs WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count audit: %v", err)
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(`SELECT id,entity_type,entity_id,action,details,operator,created_at FROM audit_logs WHERE `+w+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, Errf("list audit: %v", err)
	}
	defer rows.Close()
	items := []*AuditLog{}
	for rows.Next() {
		a := &AuditLog{}
		var details, op sql.NullString
		if err := rows.Scan(&a.ID, &a.EntityType, &a.EntityID, &a.Action, &details, &op, &a.CreatedAt); err != nil {
			return nil, Errf("scan audit: %v", err)
		}
		a.Details = ns(details)
		a.Operator = ns(op)
		items = append(items, a)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

func (svc *Service) scanCare(r scanner) (*CareRecord, error) {
	cr := &CareRecord{}
	var content, del sql.NullString
	err := r.Scan(&cr.ID, &cr.ReservationID, &cr.PetID, &cr.Type, &content, &cr.RecordedBy, &cr.RecordedAt, &cr.CreatedAt, &cr.UpdatedAt, &del)
	cr.Content = ns(content)
	cr.DeletedAt = ns(del)
	return cr, err
}

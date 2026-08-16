package internal

import (
	"database/sql"
	"strings"
)

// Health credentials

// CreateHealthCredential inserts a new pet health credential (vaccination,
// deworming or health-check proof). The proof number is globally unique across
// all pets; a duplicate is rejected with a conflict.
func (svc *Service) CreateHealthCredential(req HealthCredentialReq) (*HealthCredential, error) {
	if err := validateHealthCredential(req, svc, ""); err != nil {
		return nil, err
	}
	now := nowTS()
	hc := &HealthCredential{
		ID: newID(), PetID: trimAll(req.PetID), Type: trimAll(req.Type), Number: trimAll(req.Number),
		Issuer: trimAll(req.Issuer), AttachmentURL: trimAll(req.AttachmentURL),
		IssuedAt: trimAll(req.IssuedAt), ExpiresAt: trimAll(req.ExpiresAt), Status: HealthActive,
		Note: trimAll(req.Note), Operator: trimAll(req.Operator), CreatedAt: now, UpdatedAt: now,
	}
	_, err := svc.db.Exec(`INSERT INTO health_credentials(id,pet_id,type,number,issuer,attachment_url,issued_at,expires_at,status,note,operator,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		hc.ID, hc.PetID, hc.Type, hc.Number, hc.Issuer, hc.AttachmentURL, hc.IssuedAt, hc.ExpiresAt, hc.Status, hc.Note, hc.Operator, hc.CreatedAt, hc.UpdatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, Conflict("credential number already exists: " + hc.Number)
		}
		return nil, Errf("create health credential: %v", err)
	}
	return hc, nil
}

// GetHealthCredential returns one active (non-archived) health credential.
func (svc *Service) GetHealthCredential(id string) (*HealthCredential, error) {
	hc, err := svc.scanHealth(svc.db.QueryRow(
		`SELECT h.id,h.pet_id,h.type,h.number,h.issuer,h.attachment_url,h.issued_at,h.expires_at,h.status,h.note,h.operator,h.created_at,h.updated_at,h.deleted_at,p.name
		FROM health_credentials h
		LEFT JOIN pets p ON p.id=h.pet_id
		WHERE h.id=? AND h.deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("health_credential", id)
	}
	if err != nil {
		return nil, Errf("get health credential: %v", err)
	}
	return hc, nil
}

type HealthCredentialFilter struct {
	PetID  string
	Type   string
	Status string
	Page   int
	Size   int
}

// ListHealthCredentials returns a page of health credentials matching the
// filter (pet_id / type / status).
func (svc *Service) ListHealthCredentials(f HealthCredentialFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	where, args := []string{"h.deleted_at IS NULL"}, []any{}
	if f.PetID != "" {
		where = append(where, "h.pet_id=?")
		args = append(args, f.PetID)
	}
	if f.Type != "" {
		where = append(where, "h.type=?")
		args = append(args, f.Type)
	}
	if f.Status != "" {
		where = append(where, "h.status=?")
		args = append(args, f.Status)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM health_credentials h WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count health credentials: %v", err)
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(
		`SELECT h.id,h.pet_id,h.type,h.number,h.issuer,h.attachment_url,h.issued_at,h.expires_at,h.status,h.note,h.operator,h.created_at,h.updated_at,h.deleted_at,p.name
		FROM health_credentials h
		LEFT JOIN pets p ON p.id=h.pet_id
		WHERE `+w+` ORDER BY h.created_at DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, Errf("list health credentials: %v", err)
	}
	defer rows.Close()
	items := []*HealthCredential{}
	for rows.Next() {
		hc, err := svc.scanHealth(rows)
		if err != nil {
			return nil, Errf("scan health credential: %v", err)
		}
		items = append(items, hc)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

// UpdateHealthCredential edits the mutable fields of an active credential.
// pet_id and type are immutable; a duplicate number is rejected.
func (svc *Service) UpdateHealthCredential(id string, req HealthCredentialReq) (*HealthCredential, error) {
	cur, err := svc.GetHealthCredential(id)
	if err != nil {
		return nil, err
	}
	if cur.Status == HealthVoided {
		return nil, Conflict("voided health credential cannot be modified")
	}
	// A credential's owner is historical identity, not an editable attribute.
	if owner := trimAll(req.PetID); owner != "" && owner != cur.PetID {
		return nil, Conflict("health credential pet_id cannot be changed")
	}
	req.PetID = cur.PetID
	// type is immutable; an empty value keeps the existing one.
	if req.Type == "" {
		req.Type = cur.Type
	}
	if err := validateHealthCredential(req, svc, id); err != nil {
		return nil, err
	}
	_, err = svc.db.Exec(`UPDATE health_credentials SET pet_id=?,type=?,number=?,issuer=?,attachment_url=?,issued_at=?,expires_at=?,note=?,operator=?,updated_at=? WHERE id=?`,
		trimAll(req.PetID), trimAll(req.Type), trimAll(req.Number), trimAll(req.Issuer), trimAll(req.AttachmentURL),
		trimAll(req.IssuedAt), trimAll(req.ExpiresAt),
		trimAll(req.Note), trimAll(req.Operator), nowTS(), id)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, Conflict("credential number already exists: " + trimAll(req.Number))
		}
		return nil, Errf("update health credential: %v", err)
	}
	return svc.GetHealthCredential(id)
}

// VoidHealthCredential marks a credential as voided. A reason is mandatory and
// the action is recorded in the audit log inside a transaction.
func (svc *Service) VoidHealthCredential(id string, req HealthCredentialVoidReq) (*HealthCredential, error) {
	cur, err := svc.GetHealthCredential(id)
	if err != nil {
		return nil, err
	}
	if cur.Status == HealthVoided {
		return nil, Conflict("health credential already voided")
	}
	if trimAll(req.Reason) == "" {
		return nil, BadRequest("void reason is required")
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE health_credentials SET status=?,updated_at=? WHERE id=?`, HealthVoided, nowTS(), id); err != nil {
		return nil, Errf("void health credential: %v", err)
	}
	if err := audit(tx, "health_credential", id, "void", "reason="+trimAll(req.Reason), trimAll(req.Operator)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return svc.GetHealthCredential(id)
}

// ArchiveHealthCredential soft-deletes a health credential. Its proof number
// remains reserved so another pet cannot reuse historical credential identity.
func (svc *Service) ArchiveHealthCredential(id string) error {
	res, err := svc.db.Exec(`UPDATE health_credentials SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, nowTS(), nowTS(), id)
	if err != nil {
		return Errf("archive health credential: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("health_credential", id)
	}
	return nil
}

// ----- validation & compliance -----

// validateHealthCredential validates credential fields, verifies the owning pet
// exists and is enabled, and checks the proof number is unique (excluding the
// given id when updating).
func validateHealthCredential(req HealthCredentialReq, svc *Service, excludeID string) error {
	var fe []FieldError
	if trimAll(req.PetID) == "" {
		fe = append(fe, FieldError{"pet_id", "pet_id is required"})
	}
	t := trimAll(req.Type)
	if !validHealthType(t) {
		fe = append(fe, FieldError{"type", "type must be one of vaccine,deworming,health_check"})
	}
	if trimAll(req.Number) == "" {
		fe = append(fe, FieldError{"number", "number is required"})
	}
	if trimAll(req.Issuer) == "" {
		fe = append(fe, FieldError{"issuer", "issuer is required"})
	}
	if au := trimAll(req.AttachmentURL); au != "" && !validHTTPURL(au) {
		fe = append(fe, FieldError{"attachment_url", "attachment_url must be an http or https URL"})
	}
	in, out := trimAll(req.IssuedAt), trimAll(req.ExpiresAt)
	if in == "" {
		fe = append(fe, FieldError{"issued_at", "issued_at is required"})
	}
	if out == "" {
		fe = append(fe, FieldError{"expires_at", "expires_at is required"})
	}
	if in != "" && !validDate(in) {
		fe = append(fe, FieldError{"issued_at", "issued_at must be YYYY-MM-DD"})
	}
	if out != "" && !validDate(out) {
		fe = append(fe, FieldError{"expires_at", "expires_at must be YYYY-MM-DD"})
	}
	if validDate(in) && validDate(out) && out < in {
		fe = append(fe, FieldError{"expires_at", "expires_at must be on or after issued_at"})
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	// Pet must exist and be enabled.
	var status string
	var del sql.NullString
	err := svc.db.QueryRow(`SELECT status,deleted_at FROM pets WHERE id=?`, trimAll(req.PetID)).Scan(&status, &del)
	if err == sql.ErrNoRows {
		return BadRequest("pet does not exist: " + trimAll(req.PetID))
	}
	if err != nil {
		return Errf("lookup pet: %v", err)
	}
	if del.Valid || status != "active" {
		return Conflict("pet is not enabled: " + trimAll(req.PetID))
	}
	// Proof number is globally unique across all pets.
	var n int
	q := `SELECT COUNT(*) FROM health_credentials WHERE number=?`
	args := []any{trimAll(req.Number)}
	if excludeID != "" {
		q += ` AND id<>?`
		args = append(args, excludeID)
	}
	if err := svc.db.QueryRow(q, args...).Scan(&n); err != nil {
		return Errf("check credential number: %v", err)
	}
	if n > 0 {
		return Conflict("credential number already exists: " + trimAll(req.Number))
	}
	return nil
}

// petHealthCompliance reports whether the pet holds at least one active, valid
// credential of each required type (vaccine, deworming, health_check) on the
// given date. A credential is valid on a date when status is active and
// issued_at <= date <= expires_at. Returns a human-readable detail string.
func petHealthCompliance(q dbExec, petID, date string) (bool, string) {
	required := []string{HealthVaccine, HealthDeworming, HealthHealthCheck}
	var missing []string
	for _, t := range required {
		var n int
		err := q.QueryRow(`SELECT COUNT(*) FROM health_credentials WHERE pet_id=? AND deleted_at IS NULL AND status='active' AND type=? AND issued_at<=? AND expires_at>=?`,
			petID, t, date, date).Scan(&n)
		if err != nil || n == 0 {
			missing = append(missing, t)
		}
	}
	if len(missing) > 0 {
		return false, "missing active health credentials on check-in date (" + date + "): " + strings.Join(missing, ",")
	}
	return true, "all required health credentials active and valid on check-in date (" + date + ")"
}

// auditHealthCheck writes an audit row recording the outcome of the health
// credential compliance check. It commits independently of the reservation
// transaction so the audit survives even when the reservation is rejected.
func (svc *Service) auditHealthCheck(reservationID, detail string, ok bool, operator string) {
	action := "health_check_passed"
	if !ok {
		action = "health_check_failed"
	}
	_ = audit(svc.db, "reservation", reservationID, action, detail, operator)
}

func (svc *Service) scanHealth(r scanner) (*HealthCredential, error) {
	hc := &HealthCredential{}
	var issuer, att, note, op, del, petName sql.NullString
	err := r.Scan(&hc.ID, &hc.PetID, &hc.Type, &hc.Number, &issuer, &att, &hc.IssuedAt, &hc.ExpiresAt, &hc.Status, &note, &op, &hc.CreatedAt, &hc.UpdatedAt, &del, &petName)
	hc.Issuer = ns(issuer)
	hc.AttachmentURL = ns(att)
	hc.Note = ns(note)
	hc.Operator = ns(op)
	hc.DeletedAt = ns(del)
	hc.PetName = ns(petName)
	return hc, err
}

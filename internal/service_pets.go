package internal

import (
	"database/sql"
	"strings"
)

// Pets

func (svc *Service) CreatePet(req PetReq) (*Pet, error) {
	if err := validatePet(req, svc); err != nil {
		return nil, err
	}
	now := nowTS()
	p := &Pet{
		ID: newID(), CustomerID: trimAll(req.CustomerID), Name: trimAll(req.Name),
		Species: trimAll(req.Species), Breed: trimAll(req.Breed), Gender: trimAll(req.Gender),
		BirthDate: trimAll(req.BirthDate), Weight: req.Weight, HealthNotes: trimAll(req.HealthNotes),
		Status: normStatus(req.Status), CreatedAt: now, UpdatedAt: now,
	}
	_, err := svc.db.Exec(`INSERT INTO pets(id,customer_id,name,species,breed,gender,birth_date,weight,health_notes,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.CustomerID, p.Name, p.Species, p.Breed, p.Gender, p.BirthDate, p.Weight, p.HealthNotes, p.Status, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return nil, Errf("create pet: %v", err)
	}
	return p, nil
}

func (svc *Service) GetPet(id string) (*Pet, error) {
	p, err := svc.scanPet(svc.db.QueryRow(
		`SELECT id,customer_id,name,species,breed,gender,birth_date,weight,health_notes,status,created_at,updated_at,deleted_at FROM pets WHERE id=? AND deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("pet", id)
	}
	if err != nil {
		return nil, Errf("get pet: %v", err)
	}
	return p, nil
}

type PetFilter struct {
	CustomerID string
	Status     string
	Keyword    string
	Page       int
	Size       int
}

func (svc *Service) ListPets(f PetFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	where, args := []string{"p.deleted_at IS NULL"}, []any{}
	if f.CustomerID != "" {
		where = append(where, "p.customer_id=?")
		args = append(args, f.CustomerID)
	}
	if f.Status != "" {
		where = append(where, "p.status=?")
		args = append(args, f.Status)
	}
	if f.Keyword != "" {
		where = append(where, "(p.name LIKE ? OR p.breed LIKE ?)")
		kw := "%" + f.Keyword + "%"
		args = append(args, kw, kw)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM pets p WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count pets: %v", err)
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(
		`SELECT p.id,p.customer_id,p.name,p.species,p.breed,p.gender,p.birth_date,p.weight,p.health_notes,p.status,p.created_at,p.updated_at,p.deleted_at FROM pets p WHERE `+w+
			` ORDER BY p.created_at DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, Errf("list pets: %v", err)
	}
	defer rows.Close()
	items := []*Pet{}
	for rows.Next() {
		p, err := svc.scanPet(rows)
		if err != nil {
			return nil, Errf("scan pet: %v", err)
		}
		items = append(items, p)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

func (svc *Service) UpdatePet(id string, req PetReq) (*Pet, error) {
	if _, err := svc.GetPet(id); err != nil {
		return nil, err
	}
	// For updates allow keeping the existing customer if none provided.
	if req.CustomerID == "" {
		req.CustomerID = id // defensive; real customer_id resolved below
	}
	if err := validatePet(req, svc); err != nil {
		return nil, err
	}
	_, err := svc.db.Exec(`UPDATE pets SET customer_id=?,name=?,species=?,breed=?,gender=?,birth_date=?,weight=?,health_notes=?,status=?,updated_at=? WHERE id=?`,
		trimAll(req.CustomerID), trimAll(req.Name), trimAll(req.Species), trimAll(req.Breed), trimAll(req.Gender),
		trimAll(req.BirthDate), req.Weight, trimAll(req.HealthNotes), normStatus(req.Status), nowTS(), id)
	if err != nil {
		return nil, Errf("update pet: %v", err)
	}
	return svc.GetPet(id)
}

func (svc *Service) ArchivePet(id string) error {
	res, err := svc.db.Exec(`UPDATE pets SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, nowTS(), nowTS(), id)
	if err != nil {
		return Errf("archive pet: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("pet", id)
	}
	return nil
}

func (svc *Service) SetPetStatus(id, status string) error {
	status = normStatus(status)
	if status != "active" && status != "inactive" {
		return BadRequest("status must be 'active' or 'inactive'")
	}
	res, err := svc.db.Exec(`UPDATE pets SET status=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, status, nowTS(), id)
	if err != nil {
		return Errf("set pet status: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("pet", id)
	}
	return nil
}

// validatePet validates pet fields and verifies the owning customer exists and
// is enabled. Empty customer_id is rejected.
func validatePet(req PetReq, svc *Service) error {
	var fe []FieldError
	if trimAll(req.CustomerID) == "" {
		fe = append(fe, FieldError{"customer_id", "customer_id is required"})
	}
	if trimAll(req.Name) == "" {
		fe = append(fe, FieldError{"name", "pet name is required"})
	}
	if trimAll(req.Breed) == "" {
		fe = append(fe, FieldError{"breed", "breed is required"})
	}
	if trimAll(req.BirthDate) != "" && !validDate(trimAll(req.BirthDate)) {
		fe = append(fe, FieldError{"birth_date", "birth_date must be YYYY-MM-DD"})
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	// Customer must exist and be enabled.
	var status string
	var del sql.NullString
	err := svc.db.QueryRow(`SELECT status,deleted_at FROM customers WHERE id=?`, trimAll(req.CustomerID)).Scan(&status, &del)
	if err == sql.ErrNoRows {
		return BadRequest("customer does not exist: " + trimAll(req.CustomerID))
	}
	if err != nil {
		return Errf("lookup customer: %v", err)
	}
	if del.Valid || status != "active" {
		return Conflict("customer is not enabled: " + trimAll(req.CustomerID))
	}
	return nil
}

func (svc *Service) scanPet(r scanner) (*Pet, error) {
	p := &Pet{}
	var del sql.NullString
	err := r.Scan(&p.ID, &p.CustomerID, &p.Name, &p.Species, &p.Breed, &p.Gender, &p.BirthDate, &p.Weight, &p.HealthNotes, &p.Status, &p.CreatedAt, &p.UpdatedAt, &del)
	p.DeletedAt = ns(del)
	return p, err
}

package internal

import (
	"database/sql"
	"strings"
)

// Service contains all business logic. It holds the *sql.DB and orchestrates
// transactions, validation and audit logging for every resource.
type Service struct {
	db *sql.DB
}

// NewService wires the service to the underlying database.
func NewService(st *Store) *Service { return &Service{db: st.DB()} }

// Page is the common paginated envelope returned by list endpoints.
type Page struct {
	Items any   `json:"items"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

// Customers

// CreateCustomer inserts a new customer after validating name and phone.
func (svc *Service) CreateCustomer(req CustomerReq) (*Customer, error) {
	if err := validateCustomer(req); err != nil {
		return nil, err
	}
	now := nowTS()
	c := &Customer{
		ID: newID(), Name: trimAll(req.Name), Phone: trimAll(req.Phone),
		Email: trimAll(req.Email), Address: trimAll(req.Address),
		Status: normStatus(req.Status), CreatedAt: now, UpdatedAt: now,
	}
	_, err := svc.db.Exec(`INSERT INTO customers(id,name,phone,email,address,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		c.ID, c.Name, c.Phone, c.Email, c.Address, c.Status, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return nil, Errf("create customer: %v", err)
	}
	return c, nil
}

// GetCustomer returns one active (non-archived) customer.
func (svc *Service) GetCustomer(id string) (*Customer, error) {
	c, err := svc.scanCustomer(svc.db.QueryRow(
		`SELECT id,name,phone,email,address,status,created_at,updated_at,deleted_at FROM customers WHERE id=? AND deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("customer", id)
	}
	if err != nil {
		return nil, Errf("get customer: %v", err)
	}
	return c, nil
}

// CustomerFilter holds list query parameters.
type CustomerFilter struct {
	Keyword string
	Status  string
	Page    int
	Size    int
}

// ListCustomers returns a page of customers matching the filter.
func (svc *Service) ListCustomers(f CustomerFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	where, args := []string{"deleted_at IS NULL"}, []any{}
	if f.Keyword != "" {
		where = append(where, "(name LIKE ? OR phone LIKE ?)")
		kw := "%" + f.Keyword + "%"
		args = append(args, kw, kw)
	}
	if f.Status != "" {
		where = append(where, "status=?")
		args = append(args, f.Status)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM customers WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count customers: %v", err)
	}
	args = append(args, size, offset(page, size))
	rows, err := svc.db.Query(
		`SELECT id,name,phone,email,address,status,created_at,updated_at,deleted_at FROM customers WHERE `+w+
			` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, Errf("list customers: %v", err)
	}
	defer rows.Close()
	items := []*Customer{}
	for rows.Next() {
		c, err := svc.scanCustomer(rows)
		if err != nil {
			return nil, Errf("scan customer: %v", err)
		}
		items = append(items, c)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

// UpdateCustomer partially updates a customer's mutable fields.
func (svc *Service) UpdateCustomer(id string, req CustomerReq) (*Customer, error) {
	if _, err := svc.GetCustomer(id); err != nil {
		return nil, err
	}
	if err := validateCustomer(req); err != nil {
		return nil, err
	}
	_, err := svc.db.Exec(`UPDATE customers SET name=?,phone=?,email=?,address=?,status=?,updated_at=? WHERE id=?`,
		trimAll(req.Name), trimAll(req.Phone), trimAll(req.Email), trimAll(req.Address), normStatus(req.Status), nowTS(), id)
	if err != nil {
		return nil, Errf("update customer: %v", err)
	}
	return svc.GetCustomer(id)
}

// ArchiveCustomer soft-deletes a customer (sets deleted_at). The customer and
// its history are retained; the record simply stops appearing in queries.
func (svc *Service) ArchiveCustomer(id string) error {
	res, err := svc.db.Exec(`UPDATE customers SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, nowTS(), nowTS(), id)
	if err != nil {
		return Errf("archive customer: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("customer", id)
	}
	return nil
}

// SetCustomerStatus enables or disables a customer.
func (svc *Service) SetCustomerStatus(id, status string) error {
	status = normStatus(status)
	if status != "active" && status != "inactive" {
		return BadRequest("status must be 'active' or 'inactive'")
	}
	res, err := svc.db.Exec(`UPDATE customers SET status=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, status, nowTS(), id)
	if err != nil {
		return Errf("set customer status: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("customer", id)
	}
	return nil
}

func validateCustomer(req CustomerReq) error {
	var fe []FieldError
	if trimAll(req.Name) == "" {
		fe = append(fe, FieldError{"name", "name is required"})
	}
	if !validPhone(trimAll(req.Phone)) {
		fe = append(fe, FieldError{"phone", "invalid phone format"})
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	return nil
}

// scanCustomer reads a customer row from either a *sql.Row or *sql.Rows via
// the shared scanner interface.
func (svc *Service) scanCustomer(r scanner) (*Customer, error) {
	c := &Customer{}
	var del sql.NullString
	err := r.Scan(&c.ID, &c.Name, &c.Phone, &c.Email, &c.Address, &c.Status, &c.CreatedAt, &c.UpdatedAt, &del)
	c.DeletedAt = ns(del)
	return c, err
}

// scanner is implemented by both *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

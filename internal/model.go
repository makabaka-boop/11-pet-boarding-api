package internal

import "strings"

// nowTS returns the current UTC timestamp in RFC3339. Defined in store.go.
// Domain model definitions for the pet boarding service.

// ---------- Common ----------

type Customer struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Phone     string `json:"phone"`
	Email     string `json:"email,omitempty"`
	Address   string `json:"address,omitempty"`
	Status    string `json:"status"` // active | inactive
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	DeletedAt string `json:"deleted_at,omitempty"`
}

type Pet struct {
	ID          string  `json:"id"`
	CustomerID  string  `json:"customer_id"`
	Name        string  `json:"name"`
	Species     string  `json:"species,omitempty"`
	Breed       string  `json:"breed"`
	Gender      string  `json:"gender,omitempty"`
	BirthDate   string  `json:"birth_date,omitempty"`
	Weight      float64 `json:"weight,omitempty"`
	HealthNotes string  `json:"health_notes,omitempty"`
	Status      string  `json:"status"` // active | inactive
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	DeletedAt   string  `json:"deleted_at,omitempty"`
}

type RoomType struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	DailyRate   float64 `json:"daily_rate,omitempty"`
	Capacity    int     `json:"capacity,omitempty"`
	Status      string  `json:"status"` // active | inactive
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	DeletedAt   string  `json:"deleted_at,omitempty"`
}

type Room struct {
	ID         string `json:"id"`
	RoomTypeID string `json:"room_type_id"`
	Name       string `json:"name"`
	Status     string `json:"status"` // available | occupied | maintenance
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	DeletedAt  string `json:"deleted_at,omitempty"`
}

// Reservation status values.
const (
	StatusPending    = "pending"
	StatusConfirmed  = "confirmed"
	StatusCheckedIn  = "checked_in"
	StatusCheckedOut = "checked_out"
	StatusCancelled  = "cancelled"
)

type Reservation struct {
	ID               string `json:"id"`
	CustomerID       string `json:"customer_id"`
	PetID            string `json:"pet_id"`
	RoomTypeID       string `json:"room_type_id"`
	RoomID           string `json:"room_id,omitempty"`
	CheckInDate      string `json:"check_in_date"`
	CheckOutDate     string `json:"check_out_date"`
	ActualCheckInAt  string `json:"actual_check_in_at,omitempty"`
	ActualCheckOutAt string `json:"actual_check_out_at,omitempty"`
	Status           string `json:"status"`
	CancelReason     string `json:"cancel_reason,omitempty"`
	HealthNotes      string `json:"health_notes,omitempty"`
	Handler          string `json:"handler,omitempty"`
	Notes            string `json:"notes,omitempty"`
	Operator         string `json:"operator,omitempty"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
	// Joined fields for list responses.
	CustomerName string `json:"customer_name,omitempty"`
	PetName      string `json:"pet_name,omitempty"`
	RoomTypeName string `json:"room_type_name,omitempty"`
	RoomName     string `json:"room_name,omitempty"`
}

// Care record types.
const (
	CareFeeding     = "feeding"
	CareCleaning    = "cleaning"
	CareMedication  = "medication"
	CareObservation = "observation"
)

func validCareType(t string) bool {
	switch t {
	case CareFeeding, CareCleaning, CareMedication, CareObservation:
		return true
	}
	return false
}

type CareRecord struct {
	ID            string `json:"id"`
	ReservationID string `json:"reservation_id"`
	PetID         string `json:"pet_id"`
	Type          string `json:"type"`
	Content       string `json:"content,omitempty"`
	RecordedBy    string `json:"recorded_by"`
	RecordedAt    string `json:"recorded_at"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
	DeletedAt     string `json:"deleted_at,omitempty"`
}

type AuditLog struct {
	ID         string `json:"id"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	Action     string `json:"action"`
	Details    string `json:"details,omitempty"`
	Operator   string `json:"operator,omitempty"`
	CreatedAt  string `json:"created_at"`
}

// ---------- Health credentials ----------

// Health credential types.
const (
	HealthVaccine     = "vaccine"      // 疫苗接种
	HealthDeworming   = "deworming"    // 驱虫
	HealthHealthCheck = "health_check" // 体检
)

// Health credential status values.
const (
	HealthActive = "active" // 有效
	HealthVoided = "voided" // 已作废
)

func validHealthType(t string) bool {
	switch t {
	case HealthVaccine, HealthDeworming, HealthHealthCheck:
		return true
	}
	return false
}

// HealthCredential is a pet's proof of vaccination, deworming or health check.
// A credential is "active and valid on a date" when status is active, the date
// falls within [issued_at, expires_at] and the row is not archived.
type HealthCredential struct {
	ID            string `json:"id"`
	PetID         string `json:"pet_id"`
	Type          string `json:"type"`                     // vaccine | deworming | health_check
	Number        string `json:"number"`                   // 凭证编号，全局唯一
	Issuer        string `json:"issuer"`                   // 签发机构
	AttachmentURL string `json:"attachment_url,omitempty"` // 凭证附件地址（http/https）
	IssuedAt      string `json:"issued_at"`                // YYYY-MM-DD
	ExpiresAt     string `json:"expires_at"`               // YYYY-MM-DD
	Status        string `json:"status"`                   // active | voided
	Note          string `json:"note,omitempty"`
	Operator      string `json:"operator,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
	DeletedAt     string `json:"deleted_at,omitempty"`
	// Joined fields for list responses.
	PetName string `json:"pet_name,omitempty"`
}

// ---------- Request DTOs ----------

type CustomerReq struct {
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`
	Address string `json:"address"`
	Status  string `json:"status"`
}

type PetReq struct {
	CustomerID  string  `json:"customer_id"`
	Name        string  `json:"name"`
	Species     string  `json:"species"`
	Breed       string  `json:"breed"`
	Gender      string  `json:"gender"`
	BirthDate   string  `json:"birth_date"`
	Weight      float64 `json:"weight"`
	HealthNotes string  `json:"health_notes"`
	Status      string  `json:"status"`
}

type RoomTypeReq struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	DailyRate   float64 `json:"daily_rate"`
	Capacity    int     `json:"capacity"`
	Status      string  `json:"status"`
}

type RoomReq struct {
	RoomTypeID string `json:"room_type_id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
}

type ReservationReq struct {
	CustomerID   string `json:"customer_id"`
	PetID        string `json:"pet_id"`
	RoomTypeID   string `json:"room_type_id"`
	RoomID       string `json:"room_id"`
	CheckInDate  string `json:"check_in_date"`
	CheckOutDate string `json:"check_out_date"`
	Notes        string `json:"notes"`
	Operator     string `json:"operator"`
}

type ConfirmReq struct {
	Operator string `json:"operator"`
}

type CheckInReq struct {
	RoomID   string `json:"room_id"`
	Handler  string `json:"handler"`
	Operator string `json:"operator"`
}

type CheckOutReq struct {
	HealthNotes string `json:"health_notes"`
	Operator    string `json:"operator"`
}

type CancelReq struct {
	Reason   string `json:"reason"`
	Operator string `json:"operator"`
}

type CareRecordReq struct {
	Type       string `json:"type"`
	Content    string `json:"content"`
	RecordedBy string `json:"recorded_by"`
	RecordedAt string `json:"recorded_at"`
}

type HealthCredentialReq struct {
	PetID         string `json:"pet_id"`
	Type          string `json:"type"`
	Number        string `json:"number"`
	Issuer        string `json:"issuer"`         // 签发机构（必填）
	AttachmentURL string `json:"attachment_url"` // 附件地址（可选，非空时须为 http/https）
	IssuedAt      string `json:"issued_at"`
	ExpiresAt     string `json:"expires_at"`
	Note          string `json:"note"`
	Operator      string `json:"operator"`
}

type HealthCredentialVoidReq struct {
	Reason   string `json:"reason"`
	Operator string `json:"operator"`
}

// trimAll is a small helper used by handlers to normalise string input.
func trimAll(s string) string { return strings.TrimSpace(s) }

package internal

import (
	"path/filepath"
	"testing"
)

// newTestService opens a fresh temporary database and returns a Service.
func newTestService(t *testing.T) *Service {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewService(st)
}

// firstRoom returns the first seeded room type and one of its rooms.
func firstRoom(t *testing.T, svc *Service) (rtID, roomID string) {
	t.Helper()
	page, _ := svc.ListRoomTypes(RoomTypeFilter{Page: 1, Size: 10})
	rts := page.Items.([]*RoomType)
	if len(rts) == 0 {
		t.Fatal("no seeded room types")
	}
	rtID = rts[0].ID
	rpage, _ := svc.ListRooms(RoomFilter{RoomTypeID: rtID, Page: 1, Size: 10})
	rooms := rpage.Items.([]*Room)
	if len(rooms) == 0 {
		t.Fatal("no seeded rooms")
	}
	return rtID, rooms[0].ID
}

// seedCustomerPet creates a customer and an associated pet, returning their IDs
// plus the first room type / room IDs from the seed data.
func seedCustomerPet(t *testing.T, svc *Service) (custID, petID, rtID, roomID string) {
	t.Helper()
	c, err := svc.CreateCustomer(CustomerReq{Name: "张三", Phone: "13800138000"})
	if err != nil {
		t.Fatalf("create customer: %v", err)
	}
	p, err := svc.CreatePet(PetReq{CustomerID: c.ID, Name: "豆豆", Breed: "金毛"})
	if err != nil {
		t.Fatalf("create pet: %v", err)
	}
	rtID, roomID = firstRoom(t, svc)
	return c.ID, p.ID, rtID, roomID
}

// seedPetHealth issues all three required health credential types for a pet so
// that a reservation check-in compliance check passes. The validity window
// covers the typical near-future reservation dates used in tests.
func seedPetHealth(t *testing.T, svc *Service, petID string) {
	t.Helper()
	for _, typ := range []string{HealthVaccine, HealthDeworming, HealthHealthCheck} {
		if _, err := svc.CreateHealthCredential(HealthCredentialReq{
			PetID: petID, Type: typ, Number: newID(), Issuer: "市动物医院",
			IssuedAt: dateDays(-30), ExpiresAt: dateDays(60), Operator: "vet",
		}); err != nil {
			t.Fatalf("create health credential %s: %v", typ, err)
		}
	}
}

func TestSeedCreatesRoomTypes(t *testing.T) {
	svc := newTestService(t)
	page, _ := svc.ListRoomTypes(RoomTypeFilter{Page: 1, Size: 100})
	if len(page.Items.([]*RoomType)) != 4 {
		t.Fatalf("expected 4 seeded room types, got %d", len(page.Items.([]*RoomType)))
	}
}

func TestCustomerPhoneValidation(t *testing.T) {
	svc := newTestService(t)
	_, err := svc.CreateCustomer(CustomerReq{Name: "李四", Phone: "not-a-phone"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40001 {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestPetRequiresActiveCustomer(t *testing.T) {
	svc := newTestService(t)
	if _, err := svc.CreatePet(PetReq{CustomerID: "nope", Name: "x", Breed: "y"}); err == nil {
		t.Fatal("expected error for missing customer")
	}
	c, _ := svc.CreateCustomer(CustomerReq{Name: "王五", Phone: "13900139000"})
	_ = svc.SetCustomerStatus(c.ID, "inactive")
	_, err := svc.CreatePet(PetReq{CustomerID: c.ID, Name: "x", Breed: "y"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestReservationDateValidation(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	_, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(3), CheckOutDate: dateDays(2),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestReservationPetOverlap(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	seedPetHealth(t, svc, pet)
	if _, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5),
	}); err != nil {
		t.Fatalf("create r1: %v", err)
	}
	// overlapping dates for the same pet -> conflict
	_, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(4), CheckOutDate: dateDays(7),
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected overlap conflict, got %v", err)
	}
	// non-overlapping future dates for the same pet -> allowed
	if _, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(6), CheckOutDate: dateDays(8),
	}); err != nil {
		t.Fatalf("expected non-overlap to succeed, got %v", err)
	}
}

func TestReservationRoomOverlap(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	seedPetHealth(t, svc, pet)
	// second pet so pet overlap does not interfere
	c2, _ := svc.CreateCustomer(CustomerReq{Name: "赵六", Phone: "13700137000"})
	p2, _ := svc.CreatePet(PetReq{CustomerID: c2.ID, Name: "小白", Breed: "泰迪"})
	seedPetHealth(t, svc, p2.ID)
	if _, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt, RoomID: room,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5),
	}); err != nil {
		t.Fatalf("create with room: %v", err)
	}
	// same room, overlapping dates, different pet -> room conflict
	_, err := svc.CreateReservation(ReservationReq{
		CustomerID: c2.ID, PetID: p2.ID, RoomTypeID: rt, RoomID: room,
		CheckInDate: dateDays(4), CheckOutDate: dateDays(7),
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected room overlap conflict, got %v", err)
	}
}

// TestServiceFullWorkflow exercises the confirm→check-in→care→check-out flow
// and the terminal-state rules at the service layer.
func TestServiceFullWorkflow(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	seedPetHealth(t, svc, pet)
	r, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(1), CheckOutDate: dateDays(3), Operator: "desk",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != StatusPending {
		t.Fatalf("expected pending, got %s", r.Status)
	}
	if _, err := svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if _, err := svc.CheckInReservation(r.ID, CheckInReq{RoomID: room, Handler: "护士A", Operator: "mgr"}); err != nil {
		t.Fatalf("check-in: %v", err)
	}
	rm, _ := svc.GetRoom(room)
	if rm.Status != "occupied" {
		t.Fatalf("expected room occupied, got %s", rm.Status)
	}
	// care record with future timestamp rejected
	_, err = svc.CreateCareRecord(r.ID, CareRecordReq{Type: CareObservation, Content: "ok", RecordedBy: "n", RecordedAt: "2099-01-01T00:00:00Z"})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for future timestamp, got %v", err)
	}
	// check-out requires health notes
	if _, err := svc.CheckOutReservation(r.ID, CheckOutReq{Operator: "mgr"}); err == nil {
		t.Fatal("expected error when health notes missing")
	}
	if _, err := svc.CheckOutReservation(r.ID, CheckOutReq{HealthNotes: "健康", Operator: "mgr"}); err != nil {
		t.Fatalf("check-out: %v", err)
	}
	rm, _ = svc.GetRoom(room)
	if rm.Status != "available" {
		t.Fatalf("expected room available after checkout, got %s", rm.Status)
	}
	// terminal status: cannot cancel a checked-out reservation
	if _, err := svc.CancelReservation(r.ID, CancelReq{Reason: "x", Operator: "mgr"}); err == nil {
		t.Fatal("expected error cancelling checked-out reservation")
	}
	// in-store should now be empty
	page, _ := svc.InStorePets()
	if page.Total != 0 {
		t.Fatalf("expected 0 in-store, got %d", page.Total)
	}
}

// TestHealthCredentialCRUD exercises create/get/update/list/void/archive.
func TestHealthCredentialCRUD(t *testing.T) {
	svc := newTestService(t)
	_, pet, _, _ := seedCustomerPet(t, svc)

	hc, err := svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthVaccine, Number: "VAX-2026-001", Issuer: "市动物医院",
		AttachmentURL: "https://cdn.example.com/vax-2026-001.pdf",
		IssuedAt:      dateDays(-10), ExpiresAt: dateDays(30), Note: "rabies", Operator: "vet",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if hc.Status != HealthActive {
		t.Fatalf("expected active status, got %s", hc.Status)
	}
	if hc.Issuer != "市动物医院" {
		t.Fatalf("unexpected issuer: %s", hc.Issuer)
	}
	if hc.AttachmentURL != "https://cdn.example.com/vax-2026-001.pdf" {
		t.Fatalf("unexpected attachment_url: %s", hc.AttachmentURL)
	}

	// get
	got, err := svc.GetHealthCredential(hc.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Number != "VAX-2026-001" || got.Issuer != "市动物医院" || got.AttachmentURL != "https://cdn.example.com/vax-2026-001.pdf" {
		t.Fatalf("unexpected credential: %+v", got)
	}

	// update note + expiry + issuer + attachment
	upd, err := svc.UpdateHealthCredential(hc.ID, HealthCredentialReq{
		PetID: pet, Type: HealthVaccine, Number: "VAX-2026-001", Issuer: "区防疫站",
		AttachmentURL: "https://cdn.example.com/vax-2026-001-v2.pdf",
		IssuedAt:      dateDays(-10), ExpiresAt: dateDays(45), Note: "rabies booster", Operator: "vet",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.Note != "rabies booster" || upd.ExpiresAt != dateDays(45) {
		t.Fatalf("update did not apply: %+v", upd)
	}
	if upd.Issuer != "区防疫站" || upd.AttachmentURL != "https://cdn.example.com/vax-2026-001-v2.pdf" {
		t.Fatalf("update did not apply issuer/attachment: %+v", upd)
	}

	// list filter by pet + type
	p, _ := svc.ListHealthCredentials(HealthCredentialFilter{PetID: pet, Type: HealthVaccine, Page: 1, Size: 10})
	if p.Total != 1 {
		t.Fatalf("expected 1 credential, got %d", p.Total)
	}

	// void requires a reason
	if _, err := svc.VoidHealthCredential(hc.ID, HealthCredentialVoidReq{Reason: "", Operator: "mgr"}); err == nil {
		t.Fatal("expected error when void reason missing")
	}
	voided, err := svc.VoidHealthCredential(hc.ID, HealthCredentialVoidReq{Reason: "凭证录入错误", Operator: "mgr"})
	if err != nil {
		t.Fatalf("void: %v", err)
	}
	if voided.Status != HealthVoided {
		t.Fatalf("expected voided status, got %s", voided.Status)
	}
	// voided credential cannot be modified
	if _, err := svc.UpdateHealthCredential(hc.ID, HealthCredentialReq{Note: "x", Operator: "v"}); err == nil {
		t.Fatal("expected error modifying voided credential")
	}
	// double void -> conflict
	if _, err := svc.VoidHealthCredential(hc.ID, HealthCredentialVoidReq{Reason: "again", Operator: "mgr"}); err == nil {
		t.Fatal("expected error double-voiding")
	}

	// audit log records the void
	ap, _ := svc.ListAuditLogs("health_credential", hc.ID, 1, 10)
	if ap.Total == 0 {
		t.Fatalf("expected void audit entry")
	}

	// archive soft-deletes
	if err := svc.ArchiveHealthCredential(hc.ID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := svc.GetHealthCredential(hc.ID); err == nil {
		t.Fatal("expected not found after archive")
	}
}

// TestHealthCredentialUniqueNumber enforces that the same proof number cannot be
// reused by a different pet (or the same pet) while the original is live.
func TestHealthCredentialUniqueNumber(t *testing.T) {
	svc := newTestService(t)
	_, pet, _, _ := seedCustomerPet(t, svc)
	c2, _ := svc.CreateCustomer(CustomerReq{Name: "钱七", Phone: "13600136000"})
	p2, _ := svc.CreatePet(PetReq{CustomerID: c2.ID, Name: "小黑", Breed: "拉布拉多"})

	first, err := svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthVaccine, Number: "DUP-001", Issuer: "市动物医院",
		IssuedAt: dateDays(-1), ExpiresAt: dateDays(10), Operator: "vet",
	})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	// same number, different pet -> conflict
	_, err = svc.CreateHealthCredential(HealthCredentialReq{
		PetID: p2.ID, Type: HealthDeworming, Number: "DUP-001", Issuer: "市动物医院",
		IssuedAt: dateDays(-1), ExpiresAt: dateDays(10), Operator: "vet",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for duplicate number, got %v", err)
	}
	// same number, same pet -> still conflict
	_, err = svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthDeworming, Number: "DUP-001", Issuer: "市动物医院",
		IssuedAt: dateDays(-1), ExpiresAt: dateDays(10), Operator: "vet",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for duplicate number on same pet, got %v", err)
	}
	// Soft deletion must not release a historical proof number to another pet.
	if err := svc.ArchiveHealthCredential(first.ID); err != nil {
		t.Fatalf("archive first credential: %v", err)
	}
	_, err = svc.CreateHealthCredential(HealthCredentialReq{
		PetID: p2.ID, Type: HealthVaccine, Number: "DUP-001", Issuer: "区动物医院",
		IssuedAt: dateDays(-1), ExpiresAt: dateDays(10), Operator: "vet",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for archived credential number reuse, got %v", err)
	}
}

func TestHealthCredentialOwnerCannotBeChanged(t *testing.T) {
	svc := newTestService(t)
	cust, pet, _, _ := seedCustomerPet(t, svc)
	other, err := svc.CreatePet(PetReq{CustomerID: cust, Name: "花花", Breed: "英短"})
	if err != nil {
		t.Fatalf("create second pet: %v", err)
	}
	hc, err := svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthVaccine, Number: "OWNER-001", Issuer: "市动物医院",
		IssuedAt: dateDays(-1), ExpiresAt: dateDays(30), Operator: "vet",
	})
	if err != nil {
		t.Fatalf("create health credential: %v", err)
	}
	_, err = svc.UpdateHealthCredential(hc.ID, HealthCredentialReq{
		PetID: other.ID, Type: hc.Type, Number: hc.Number, Issuer: hc.Issuer,
		IssuedAt: hc.IssuedAt, ExpiresAt: hc.ExpiresAt, Operator: "vet",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict when changing credential owner, got %v", err)
	}
	got, err := svc.GetHealthCredential(hc.ID)
	if err != nil {
		t.Fatalf("get health credential: %v", err)
	}
	if got.PetID != pet {
		t.Fatalf("credential owner changed: got %s want %s", got.PetID, pet)
	}
}

// TestHealthCredentialValidation covers type/date errors.
func TestHealthCredentialValidation(t *testing.T) {
	svc := newTestService(t)
	_, pet, _, _ := seedCustomerPet(t, svc)
	// invalid type
	_, err := svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: "unknown", Number: "X", Issuer: "市动物医院", IssuedAt: dateDays(-1), ExpiresAt: dateDays(1),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for bad type, got %v", err)
	}
	// expires before issued
	_, err = svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthVaccine, Number: "Y", Issuer: "市动物医院", IssuedAt: dateDays(5), ExpiresAt: dateDays(1),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for dates, got %v", err)
	}
	// missing issuer -> validation error
	_, err = svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthVaccine, Number: "NO-ISSUER", IssuedAt: dateDays(-1), ExpiresAt: dateDays(1),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for missing issuer, got %v", err)
	}
	// invalid attachment_url -> validation error
	_, err = svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthVaccine, Number: "BAD-URL", Issuer: "市动物医院", AttachmentURL: "not-a-url",
		IssuedAt: dateDays(-1), ExpiresAt: dateDays(1),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for bad attachment_url, got %v", err)
	}
	// missing pet (fields otherwise valid so it reaches the pet lookup)
	_, err = svc.CreateHealthCredential(HealthCredentialReq{
		PetID: "nope", Type: HealthVaccine, Number: "Z", Issuer: "市动物医院", IssuedAt: dateDays(-1), ExpiresAt: dateDays(1),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40000 {
		t.Fatalf("expected bad request for missing pet, got %v", err)
	}
}

// TestReservationRequiresHealthCredentials verifies the compliance gate: a pet
// without all three active credentials on the check-in day cannot create or
// confirm a reservation, and the outcome is audited.
func TestReservationRequiresHealthCredentials(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	// no credentials yet -> create must be rejected
	_, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5), Operator: "desk",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for missing credentials, got %v", err)
	}
	// a health_check_failed audit row should have been written
	ap, _ := svc.ListAuditLogs("reservation", "", 1, 50)
	var sawFail bool
	for _, a := range ap.Items.([]*AuditLog) {
		if a.Action == "health_check_failed" {
			sawFail = true
		}
	}
	if !sawFail {
		t.Fatal("expected a health_check_failed audit entry")
	}

	// issue only vaccine + deworming -> still missing health_check
	seedPartial := func(types []string) {
		for _, typ := range types {
			svc.CreateHealthCredential(HealthCredentialReq{
				PetID: pet, Type: typ, Number: typ + "-1", Issuer: "市动物医院",
				IssuedAt: dateDays(-10), ExpiresAt: dateDays(30), Operator: "vet",
			})
		}
	}
	seedPartial([]string{HealthVaccine, HealthDeworming})
	_, err = svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5), Operator: "desk",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict while health_check missing, got %v", err)
	}

	// add health_check -> now creation succeeds
	svc.CreateHealthCredential(HealthCredentialReq{
		PetID: pet, Type: HealthHealthCheck, Number: "hc-1", Issuer: "市动物医院",
		IssuedAt: dateDays(-10), ExpiresAt: dateDays(30), Operator: "vet",
	})
	r, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5), Operator: "desk",
	})
	if err != nil {
		t.Fatalf("expected create to succeed, got %v", err)
	}
	// confirm also re-checks and passes
	if _, err := svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"}); err != nil {
		t.Fatalf("expected confirm to succeed, got %v", err)
	}
}

// TestReservationConfirmRevokedCredential verifies that voiding a credential
// after creation blocks confirmation (the re-check on confirm fails).
func TestReservationConfirmRevokedCredential(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	seedPetHealth(t, svc, pet)
	r, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5), Operator: "desk",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// void the vaccine credential -> confirm must now fail
	p, _ := svc.ListHealthCredentials(HealthCredentialFilter{PetID: pet, Type: HealthVaccine, Page: 1, Size: 10})
	vacs := p.Items.([]*HealthCredential)
	if len(vacs) == 0 {
		t.Fatal("expected a vaccine credential")
	}
	if _, err := svc.VoidHealthCredential(vacs[0].ID, HealthCredentialVoidReq{Reason: "过期", Operator: "mgr"}); err != nil {
		t.Fatalf("void: %v", err)
	}
	_, err = svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected confirm to fail after voiding vaccine, got %v", err)
	}
}

// TestHealthCredentialInactiveOnCheckInDate ensures a credential whose validity
// window does not cover the check-in date does not satisfy compliance.
func TestHealthCredentialInactiveOnCheckInDate(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	// credentials valid only in the past relative to the check-in day
	for _, typ := range []string{HealthVaccine, HealthDeworming, HealthHealthCheck} {
		svc.CreateHealthCredential(HealthCredentialReq{
			PetID: pet, Type: typ, Number: typ + "-past", Issuer: "市动物医院",
			IssuedAt: dateDays(-60), ExpiresAt: dateDays(-10), Operator: "vet",
		})
	}
	_, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5), Operator: "desk",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for expired credentials, got %v", err)
	}
}

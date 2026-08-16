package internal

import (
	"path/filepath"
	"testing"
	"time"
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
	// second pet so pet overlap does not interfere
	c2, _ := svc.CreateCustomer(CustomerReq{Name: "赵六", Phone: "13700137000"})
	p2, _ := svc.CreatePet(PetReq{CustomerID: c2.ID, Name: "小白", Breed: "泰迪"})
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

// ----- Maintenance tests (iteration 3) -----

// maintWindow builds an RFC3339 maintenance window for day d, hour h1->h2 (UTC).
func maintWindow(day int, h1, h2 int) (string, string) {
	return dateRFC(day, h1), dateRFC(day, h2)
}

// dateRFC returns an RFC3339 timestamp on the given day offset (relative to
// today) at the given UTC hour.
func dateRFC(day, hour int) string {
	return time.Now().UTC().AddDate(0, 0, day).Add(time.Duration(hour) * time.Hour).Format(time.RFC3339)
}

func TestMaintenanceCreateValidation(t *testing.T) {
	svc := newTestService(t)
	_, _, _, room := seedCustomerPet(t, svc)
	// invalid type
	_, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: "painting",
		PlannedStart: dateRFC(2, 8), PlannedEnd: dateRFC(2, 10),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for bad type, got %v", err)
	}
	// end not after start
	_, err = svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(2, 10), PlannedEnd: dateRFC(2, 8),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for end<=start, got %v", err)
	}
	// bad RFC3339
	_, err = svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: "2026-08-16 08:00", PlannedEnd: dateRFC(2, 10),
	})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error for bad rfc3339, got %v", err)
	}
}

func TestMaintenanceLifecycle(t *testing.T) {
	svc := newTestService(t)
	_, _, _, room := seedCustomerPet(t, svc)
	ps, pe := maintWindow(3, 8, 10)
	m, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintDisinfection,
		PlannedStart: ps, PlannedEnd: pe, Assignee: "保洁A", Description: "全面消毒", Operator: "mgr",
	})
	if err != nil {
		t.Fatalf("create maintenance: %v", err)
	}
	if m.Status != MaintScheduled {
		t.Fatalf("expected scheduled, got %s", m.Status)
	}
	// modify while scheduled is allowed
	if _, err := svc.UpdateMaintenance(m.ID, MaintenanceReq{
		RoomID: room, MaintenanceType: MaintRepair, PlannedStart: ps, PlannedEnd: pe,
		Assignee: "维修B", Operator: "mgr",
	}); err != nil {
		t.Fatalf("update maintenance: %v", err)
	}
	// start -> room goes maintenance
	if _, err := svc.StartMaintenance(m.ID, MaintenanceActionReq{Operator: "mgr"}); err != nil {
		t.Fatalf("start maintenance: %v", err)
	}
	rm, _ := svc.GetRoom(room)
	if rm.Status != "maintenance" {
		t.Fatalf("expected room maintenance, got %s", rm.Status)
	}
	// cannot modify in-progress maintenance
	if _, err := svc.UpdateMaintenance(m.ID, MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning, PlannedStart: ps, PlannedEnd: pe,
	}); err == nil {
		t.Fatal("expected error modifying in-progress maintenance")
	}
	// complete -> room released, status completed
	if _, err := svc.CompleteMaintenance(m.ID, MaintenanceCompleteReq{CompletionNotes: "已完成", Operator: "mgr"}); err != nil {
		t.Fatalf("complete maintenance: %v", err)
	}
	rm, _ = svc.GetRoom(room)
	if rm.Status != "available" {
		t.Fatalf("expected room available after complete, got %s", rm.Status)
	}
	got, _ := svc.GetMaintenance(m.ID)
	if got.Status != MaintCompleted || got.CompletionNotes != "已完成" {
		t.Fatalf("unexpected maintenance state: %+v", got)
	}
	// terminal: cannot cancel a completed order
	if _, err := svc.CancelMaintenance(m.ID, MaintenanceCancelReq{Operator: "mgr"}); err == nil {
		t.Fatal("expected error cancelling completed maintenance")
	}
}

func TestMaintenanceCancelReleasesRoom(t *testing.T) {
	svc := newTestService(t)
	_, _, _, room := seedCustomerPet(t, svc)
	ps, pe := maintWindow(3, 8, 10)
	m, _ := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning, PlannedStart: ps, PlannedEnd: pe, Operator: "mgr",
	})
	if _, err := svc.StartMaintenance(m.ID, MaintenanceActionReq{Operator: "mgr"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := svc.CancelMaintenance(m.ID, MaintenanceCancelReq{CompletionNotes: "改期", Operator: "mgr"}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	rm, _ := svc.GetRoom(room)
	if rm.Status != "available" {
		t.Fatalf("expected room available after cancel, got %s", rm.Status)
	}
}

func TestMaintenanceKeepsRoomWhenAnotherInProgress(t *testing.T) {
	svc := newTestService(t)
	_, _, _, room := seedCustomerPet(t, svc)
	// two non-overlapping maintenance orders on the same room
	m1, _ := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(3, 8), PlannedEnd: dateRFC(3, 9), Operator: "mgr",
	})
	m2, _ := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintDisinfection,
		PlannedStart: dateRFC(4, 8), PlannedEnd: dateRFC(4, 9), Operator: "mgr",
	})
	if _, err := svc.StartMaintenance(m1.ID, MaintenanceActionReq{Operator: "mgr"}); err != nil {
		t.Fatalf("start m1: %v", err)
	}
	if _, err := svc.StartMaintenance(m2.ID, MaintenanceActionReq{Operator: "mgr"}); err != nil {
		t.Fatalf("start m2: %v", err)
	}
	// completing m1 must NOT release the room: m2 is still in progress
	if _, err := svc.CompleteMaintenance(m1.ID, MaintenanceCompleteReq{Operator: "mgr"}); err != nil {
		t.Fatalf("complete m1: %v", err)
	}
	rm, _ := svc.GetRoom(room)
	if rm.Status != "maintenance" {
		t.Fatalf("expected room still maintenance (m2 active), got %s", rm.Status)
	}
	// completing m2 now releases the room
	if _, err := svc.CompleteMaintenance(m2.ID, MaintenanceCompleteReq{Operator: "mgr"}); err != nil {
		t.Fatalf("complete m2: %v", err)
	}
	rm, _ = svc.GetRoom(room)
	if rm.Status != "available" {
		t.Fatalf("expected room available after m2 completes, got %s", rm.Status)
	}
}

// TestMaintenanceOverlapWithReservation verifies the maintenance window must not
// overlap a confirmed/checked-in reservation for the room.
func TestMaintenanceOverlapWithReservation(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	// reservation 09..+3 (relative days), confirmed
	r, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt, RoomID: room,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(4), Operator: "desk",
	})
	if err != nil {
		t.Fatalf("create reservation: %v", err)
	}
	if _, err := svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	// maintenance on day 3 (inside the stay) -> conflict
	_, err = svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(3, 8), PlannedEnd: dateRFC(3, 10), Operator: "mgr",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected overlap conflict, got %v", err)
	}
	// maintenance on day 5 (after checkout day) -> allowed
	m, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(5, 8), PlannedEnd: dateRFC(5, 10), Operator: "mgr",
	})
	if err != nil {
		t.Fatalf("expected non-overlap to succeed, got %v", err)
	}
	if m.Status != MaintScheduled {
		t.Fatalf("expected scheduled, got %s", m.Status)
	}
}

// TestMaintenanceBlocksCheckIn ensures a room that is currently under
// maintenance (in_progress) cannot be checked into.
func TestMaintenanceBlocksCheckIn(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	// maintenance window in the near future; no reservation exists yet so it
	// can be created and started cleanly.
	m, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintRepair,
		PlannedStart: dateRFC(3, 8), PlannedEnd: dateRFC(3, 18), Operator: "mgr",
	})
	if err != nil {
		t.Fatalf("create maintenance: %v", err)
	}
	if _, err := svc.StartMaintenance(m.ID, MaintenanceActionReq{Operator: "mgr"}); err != nil {
		t.Fatalf("start maintenance: %v", err)
	}
	// room is now in maintenance -> a reservation whose stay lies AFTER the
	// maintenance window still cannot check in because the room is in the
	// maintenance state.
	r, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt, RoomID: room,
		CheckInDate: dateDays(5), CheckOutDate: dateDays(7), Operator: "desk",
	})
	if err != nil {
		t.Fatalf("create reservation: %v", err)
	}
	if _, err := svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	_, err = svc.CheckInReservation(r.ID, CheckInReq{RoomID: room, Handler: "护理员A", Operator: "mgr"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected check-in conflict for maintenance room, got %v", err)
	}
	// complete the maintenance -> room available -> check-in now succeeds
	if _, err := svc.CompleteMaintenance(m.ID, MaintenanceCompleteReq{Operator: "mgr"}); err != nil {
		t.Fatalf("complete maintenance: %v", err)
	}
	if _, err := svc.CheckInReservation(r.ID, CheckInReq{RoomID: room, Handler: "护理员A", Operator: "mgr"}); err != nil {
		t.Fatalf("check-in after maintenance complete: %v", err)
	}
}

// TestMaintenanceStartBlockedByCheckedInReservation ensures starting a
// maintenance that overlaps an already checked-in reservation is rejected.
func TestMaintenanceStartBlockedByCheckedInReservation(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	// reservation day 2..5, fully confirmed+checked-in before maintenance exists
	r, _ := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt, RoomID: room,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(5), Operator: "desk",
	})
	svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"})
	if _, err := svc.CheckInReservation(r.ID, CheckInReq{RoomID: room, Handler: "护理员A", Operator: "mgr"}); err != nil {
		t.Fatalf("check-in: %v", err)
	}
	// creating maintenance inside the stay is blocked (checked-in overlaps)
	_, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(3, 8), PlannedEnd: dateRFC(3, 10), Operator: "mgr",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected overlap conflict with checked-in reservation, got %v", err)
	}
}

func TestMaintenanceEarlyStartBlockedWhileRoomOccupied(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	maintenance, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(5, 8), PlannedEnd: dateRFC(5, 10), Operator: "mgr",
	})
	if err != nil {
		t.Fatalf("create future maintenance: %v", err)
	}
	reservation, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt, RoomID: room,
		CheckInDate: dateDays(1), CheckOutDate: dateDays(3), Operator: "desk",
	})
	if err != nil {
		t.Fatalf("create reservation: %v", err)
	}
	if _, err := svc.ConfirmReservation(reservation.ID, ConfirmReq{Operator: "mgr"}); err != nil {
		t.Fatalf("confirm reservation: %v", err)
	}
	if _, err := svc.CheckInReservation(reservation.ID, CheckInReq{RoomID: room, Handler: "护理员A", Operator: "mgr"}); err != nil {
		t.Fatalf("check in reservation: %v", err)
	}

	if _, err := svc.StartMaintenance(maintenance.ID, MaintenanceActionReq{Operator: "mgr"}); err == nil {
		t.Fatal("expected early maintenance start to fail while room is occupied")
	}
	gotMaintenance, err := svc.GetMaintenance(maintenance.ID)
	if err != nil {
		t.Fatalf("get maintenance: %v", err)
	}
	if gotMaintenance.Status != MaintScheduled {
		t.Fatalf("expected maintenance to remain scheduled, got %s", gotMaintenance.Status)
	}
	gotRoom, err := svc.GetRoom(room)
	if err != nil {
		t.Fatalf("get room: %v", err)
	}
	if gotRoom.Status != "occupied" {
		t.Fatalf("expected room to remain occupied, got %s", gotRoom.Status)
	}
	gotReservation, err := svc.GetReservation(reservation.ID)
	if err != nil {
		t.Fatalf("get reservation: %v", err)
	}
	if gotReservation.Status != StatusCheckedIn {
		t.Fatalf("expected reservation to remain checked in, got %s", gotReservation.Status)
	}
}

// TestReservationConfirmChecksScheduledMaintenance ensures a pending reservation
// cannot become confirmed after a conflicting maintenance order is scheduled.
func TestReservationConfirmChecksScheduledMaintenance(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	// schedule maintenance for day 3 (no reservation yet)
	m, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(3, 8), PlannedEnd: dateRFC(3, 10), Operator: "mgr",
	})
	if err != nil {
		t.Fatalf("create maintenance: %v", err)
	}
	// now create a pending reservation whose stay covers day 3
	r, _ := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt, RoomID: room,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(4), Operator: "desk",
	})
	// Confirmation must reject the overlap before conflicting active records form.
	_, err = svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected confirm conflict due to scheduled maintenance, got %v", err)
	}
	// The maintenance remains scheduled and the reservation remains pending.
	got, _ := svc.GetMaintenance(m.ID)
	if got.Status != MaintScheduled {
		t.Fatalf("expected maintenance to remain scheduled, got %s", got.Status)
	}
	rm, _ := svc.GetRoom(room)
	if rm.Status != "available" {
		t.Fatalf("expected room still available, got %s", rm.Status)
	}
	res, _ := svc.GetReservation(r.ID)
	if res.Status != StatusPending {
		t.Fatalf("expected reservation to remain pending, got %s", res.Status)
	}
}

func TestCheckInChecksScheduledMaintenanceForAssignedRoom(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	_, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: dateRFC(3, 8), PlannedEnd: dateRFC(3, 10), Operator: "mgr",
	})
	if err != nil {
		t.Fatalf("create maintenance: %v", err)
	}
	r, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(2), CheckOutDate: dateDays(4), Operator: "desk",
	})
	if err != nil {
		t.Fatalf("create reservation: %v", err)
	}
	if _, err := svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"}); err != nil {
		t.Fatalf("confirm unassigned reservation: %v", err)
	}
	_, err = svc.CheckInReservation(r.ID, CheckInReq{RoomID: room, Handler: "护理员A", Operator: "mgr"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected check-in conflict due to scheduled maintenance, got %v", err)
	}
}

func TestMaintenanceStats(t *testing.T) {
	svc := newTestService(t)
	_, _, _, room := seedCustomerPet(t, svc)
	// one scheduled, one in-progress, one completed, one cancelled
	m1, _ := svc.CreateMaintenance(MaintenanceReq{RoomID: room, MaintenanceType: MaintCleaning, PlannedStart: dateRFC(5, 8), PlannedEnd: dateRFC(5, 9), Operator: "mgr"})
	m2, _ := svc.CreateMaintenance(MaintenanceReq{RoomID: room, MaintenanceType: MaintCleaning, PlannedStart: dateRFC(6, 8), PlannedEnd: dateRFC(6, 9), Operator: "mgr"})
	m3, _ := svc.CreateMaintenance(MaintenanceReq{RoomID: room, MaintenanceType: MaintCleaning, PlannedStart: dateRFC(7, 8), PlannedEnd: dateRFC(7, 9), Operator: "mgr"})
	m4, _ := svc.CreateMaintenance(MaintenanceReq{RoomID: room, MaintenanceType: MaintCleaning, PlannedStart: dateRFC(8, 8), PlannedEnd: dateRFC(8, 9), Operator: "mgr"})
	_ = m1
	svc.StartMaintenance(m2.ID, MaintenanceActionReq{Operator: "mgr"})
	svc.StartMaintenance(m3.ID, MaintenanceActionReq{Operator: "mgr"})
	svc.CompleteMaintenance(m3.ID, MaintenanceCompleteReq{Operator: "mgr"})
	svc.CancelMaintenance(m4.ID, MaintenanceCancelReq{Operator: "mgr"})

	s, err := svc.MaintenanceSummary()
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if s.Scheduled != 1 || s.InProgress != 1 || s.Completed != 1 || s.Cancelled != 1 {
		t.Fatalf("unexpected counts: %+v", s)
	}
	if s.Pending != 2 { // scheduled + in_progress
		t.Fatalf("expected pending=2, got %d", s.Pending)
	}
	pending, _ := svc.MaintenancePendingCount()
	if pending != 2 {
		t.Fatalf("expected pending count 2, got %d", pending)
	}
}

func TestTodayMaintenanceIncludesScheduledWindowAlreadyStarted(t *testing.T) {
	svc := newTestService(t)
	_, _, _, room := seedCustomerPet(t, svc)
	dayStart, dayEnd := utcDayWindow()
	start, _ := time.Parse(time.RFC3339, dayStart)
	end, _ := time.Parse(time.RFC3339, dayEnd)
	overlapping, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintRepair,
		PlannedStart: start.Add(-4 * time.Hour).Format(time.RFC3339),
		PlannedEnd:   start.Add(4 * time.Hour).Format(time.RFC3339), Operator: "mgr",
	})
	if err != nil {
		t.Fatalf("create maintenance spanning midnight: %v", err)
	}
	if _, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintCleaning,
		PlannedStart: start.Add(-8 * time.Hour).Format(time.RFC3339),
		PlannedEnd:   start.Add(-4 * time.Hour).Format(time.RFC3339), Operator: "mgr",
	}); err != nil {
		t.Fatalf("create maintenance ending before today: %v", err)
	}
	if _, err := svc.CreateMaintenance(MaintenanceReq{
		RoomID: room, MaintenanceType: MaintDisinfection,
		PlannedStart: end.Format(time.RFC3339), PlannedEnd: end.Add(2 * time.Hour).Format(time.RFC3339), Operator: "mgr",
	}); err != nil {
		t.Fatalf("create maintenance starting tomorrow: %v", err)
	}

	todayPage, err := svc.TodayMaintenance()
	if err != nil {
		t.Fatalf("today maintenance: %v", err)
	}
	if todayPage.Total != 1 {
		t.Fatalf("expected only spanning maintenance today, got %d", todayPage.Total)
	}
	items := todayPage.Items.([]*RoomMaintenance)
	if len(items) != 1 || items[0].ID != overlapping.ID {
		t.Fatalf("unexpected today maintenance items: %+v", items)
	}
	summary, err := svc.MaintenanceSummary()
	if err != nil {
		t.Fatalf("maintenance summary: %v", err)
	}
	if summary.TodayTotal != 1 || summary.TodayPending != 1 {
		t.Fatalf("expected spanning scheduled order in today's counts, got %+v", summary)
	}
}

// TestServiceFullWorkflow exercises the confirm→check-in→care→check-out flow
// and the terminal-state rules at the service layer.
func TestServiceFullWorkflow(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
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

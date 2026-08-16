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

func TestFeedingMigrationUpgradesExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := Open(path)
	if err != nil {
		t.Fatalf("create legacy db: %v", err)
	}
	if _, err := legacy.DB().Exec(`DROP TABLE feeding_plans; DELETE FROM schema_migrations`); err != nil {
		t.Fatalf("prepare legacy db: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	upgraded, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade legacy db: %v", err)
	}
	t.Cleanup(func() { _ = upgraded.Close() })
	var table string
	if err := upgraded.DB().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='feeding_plans'`).Scan(&table); err != nil {
		t.Fatalf("feeding_plans table missing after migration: %v", err)
	}
	var versions int
	if err := upgraded.DB().QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&versions); err != nil || versions != len(migrations) {
		t.Fatalf("unexpected migration versions: count=%d err=%v", versions, err)
	}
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

// seedCheckedInReservation creates a customer+pet+reservation and advances it to
// checked_in, returning the reservation id. Feeding plans can then be created.
func seedCheckedInReservation(t *testing.T, svc *Service) string {
	t.Helper()
	cust, pet, rt, room := seedCustomerPet(t, svc)
	r, err := svc.CreateReservation(ReservationReq{
		CustomerID: cust, PetID: pet, RoomTypeID: rt,
		CheckInDate: dateDays(-1), CheckOutDate: dateDays(2), Operator: "desk",
	})
	if err != nil {
		t.Fatalf("create reservation: %v", err)
	}
	if _, err := svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if _, err := svc.CheckInReservation(r.ID, CheckInReq{RoomID: room, Handler: "护理员A", Operator: "mgr"}); err != nil {
		t.Fatalf("check-in: %v", err)
	}
	return r.ID
}

// validFeedingReq is a minimal valid feeding-plan request for today.
func validFeedingReq() FeedingPlanReq {
	return FeedingPlanReq{
		ExecutionDate: today(), TimeSlot: "08:00", FoodName: "干粮", Amount: "50g",
		Assignee: "护理员A", Operator: "desk",
	}
}

func TestFeedingPlan_CreateRequiresActiveReservation(t *testing.T) {
	svc := newTestService(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	// pending reservation -> plan rejected
	r, _ := svc.CreateReservation(ReservationReq{CustomerID: cust, PetID: pet, RoomTypeID: rt, CheckInDate: dateDays(1), CheckOutDate: dateDays(2)})
	_, err := svc.CreateFeedingPlan(r.ID, validFeedingReq())
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for pending reservation, got %v", err)
	}
}

func TestFeedingPlan_CreateAndExecute(t *testing.T) {
	svc := newTestService(t)
	resID := seedCheckedInReservation(t, svc)
	fp, err := svc.CreateFeedingPlan(resID, validFeedingReq())
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if fp.Status != PlanStatusPending {
		t.Fatalf("expected pending, got %s", fp.Status)
	}
	// detail
	got, err := svc.GetFeedingPlan(fp.ID)
	if err != nil {
		t.Fatalf("get plan: %v", err)
	}
	if got.PetName == "" {
		t.Fatalf("expected joined pet name, got empty")
	}
	// execute
	exec, err := svc.ExecuteFeedingPlan(fp.ID, ExecuteFeedingReq{ExecutedBy: "护理员A", Remarks: "全部吃完"})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if exec.Status != PlanStatusCompleted || exec.ExecutedBy != "护理员A" || exec.CompletedAt == "" {
		t.Fatalf("unexpected executed plan: %+v", exec)
	}
	// execute again -> conflict (complete once)
	_, err = svc.ExecuteFeedingPlan(fp.ID, ExecuteFeedingReq{ExecutedBy: "护理员B"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict on second execute, got %v", err)
	}
	// completed plan cannot be modified
	_, err = svc.UpdateFeedingPlan(fp.ID, FeedingPlanReq{ExecutionDate: today(), TimeSlot: "10:00", FoodName: "罐头"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict updating completed plan, got %v", err)
	}
}

func TestFeedingPlan_DateMustBeWithinReservation(t *testing.T) {
	svc := newTestService(t)
	resID := seedCheckedInReservation(t, svc)

	before := validFeedingReq()
	before.ExecutionDate = dateDays(-2)
	if _, err := svc.CreateFeedingPlan(resID, before); err == nil {
		t.Fatal("expected plan before check-in to be rejected")
	}
	after := validFeedingReq()
	after.ExecutionDate = dateDays(3)
	if _, err := svc.CreateFeedingPlan(resID, after); err == nil {
		t.Fatal("expected plan after check-out to be rejected")
	}

	checkIn := validFeedingReq()
	checkIn.ExecutionDate = dateDays(-1)
	plan, err := svc.CreateFeedingPlan(resID, checkIn)
	if err != nil {
		t.Fatalf("expected check-in boundary to be allowed: %v", err)
	}
	checkOut := validFeedingReq()
	checkOut.ExecutionDate = dateDays(2)
	if _, err := svc.CreateFeedingPlan(resID, checkOut); err != nil {
		t.Fatalf("expected check-out boundary to be allowed: %v", err)
	}

	update := validFeedingReq()
	update.ExecutionDate = dateDays(3)
	if _, err := svc.UpdateFeedingPlan(plan.ID, update); err == nil {
		t.Fatal("expected update outside reservation dates to be rejected")
	}
	stored, err := svc.GetFeedingPlan(plan.ID)
	if err != nil {
		t.Fatalf("get plan after rejected update: %v", err)
	}
	if stored.ExecutionDate != dateDays(-1) {
		t.Fatalf("rejected update changed execution date to %s", stored.ExecutionDate)
	}
}

func TestFeedingPlan_ExecuteBeforePlanDateRejected(t *testing.T) {
	svc := newTestService(t)
	resID := seedCheckedInReservation(t, svc)
	// plan for tomorrow; executing with today's timestamp is earlier than plan date
	req := validFeedingReq()
	req.ExecutionDate = dateDays(1)
	fp, _ := svc.CreateFeedingPlan(resID, req)
	_, err := svc.ExecuteFeedingPlan(fp.ID, ExecuteFeedingReq{
		ExecutedBy: "护理员A", CompletedAt: today() + "T08:00:00Z",
	})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for execution before plan date, got %v", err)
	}
	// Omitting completed_at defaults to now and must enforce the same rule.
	_, err = svc.ExecuteFeedingPlan(fp.ID, ExecuteFeedingReq{ExecutedBy: "护理员A"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict for default execution time before plan date, got %v", err)
	}
	// executing on/after the plan date (tomorrow) is allowed
	exec, err := svc.ExecuteFeedingPlan(fp.ID, ExecuteFeedingReq{
		ExecutedBy: "护理员A", CompletedAt: dateDays(1) + "T08:00:00Z",
	})
	if err != nil {
		t.Fatalf("expected execute on plan date to succeed, got %v", err)
	}
	if exec.Status != PlanStatusCompleted {
		t.Fatalf("expected completed, got %s", exec.Status)
	}
}

func TestFeedingPlan_CancelAndUpdate(t *testing.T) {
	svc := newTestService(t)
	resID := seedCheckedInReservation(t, svc)
	fp, _ := svc.CreateFeedingPlan(resID, validFeedingReq())
	// update pending plan
	upd, err := svc.UpdateFeedingPlan(fp.ID, FeedingPlanReq{ExecutionDate: today(), TimeSlot: "09:00", FoodName: "湿粮", Amount: "30g", Assignee: "护理员B", Operator: "desk"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.TimeSlot != "09:00" || upd.FoodName != "湿粮" {
		t.Fatalf("update did not apply: %+v", upd)
	}
	// cancel
	cancelled, err := svc.CancelFeedingPlan(fp.ID, CancelFeedingReq{Reason: "改喂其他", Operator: "desk"})
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if cancelled.Status != PlanStatusCancelled {
		t.Fatalf("expected cancelled, got %s", cancelled.Status)
	}
	// cancelled plan cannot be modified or executed
	if _, err := svc.UpdateFeedingPlan(fp.ID, validFeedingReq()); err == nil {
		t.Fatal("expected error updating cancelled plan")
	}
	if _, err := svc.ExecuteFeedingPlan(fp.ID, ExecuteFeedingReq{ExecutedBy: "x"}); err == nil {
		t.Fatal("expected error executing cancelled plan")
	}
}

func TestFeedingPlan_NoExecuteAfterCheckout(t *testing.T) {
	svc := newTestService(t)
	resID := seedCheckedInReservation(t, svc)
	fp, _ := svc.CreateFeedingPlan(resID, validFeedingReq())
	// check the reservation out (terminal), then executing the plan must fail
	res, _ := svc.GetReservation(resID)
	if _, err := svc.CheckOutReservation(resID, CheckOutReq{HealthNotes: "健康", Operator: "mgr"}); err != nil {
		t.Fatalf("check-out: %v", err)
	}
	_ = res
	_, err := svc.ExecuteFeedingPlan(fp.ID, ExecuteFeedingReq{ExecutedBy: "护理员A"})
	if ae, ok := err.(*APIError); !ok || ae.Code != 40900 {
		t.Fatalf("expected conflict executing plan after checkout, got %v", err)
	}
}

func TestFeedingPlan_ListAndSummary(t *testing.T) {
	svc := newTestService(t)
	resID := seedCheckedInReservation(t, svc)
	// today pending
	p1, _ := svc.CreateFeedingPlan(resID, validFeedingReq())
	// today pending, will be completed
	p2, _ := svc.CreateFeedingPlan(resID, validFeedingReq())
	if _, err := svc.ExecuteFeedingPlan(p2.ID, ExecuteFeedingReq{ExecutedBy: "护理员A"}); err != nil {
		t.Fatalf("execute p2: %v", err)
	}
	// overdue (pending, yesterday, still within the stay)
	overdueReq := validFeedingReq()
	overdueReq.ExecutionDate = dateDays(-1)
	if _, err := svc.CreateFeedingPlan(resID, overdueReq); err != nil {
		t.Fatalf("create overdue plan: %v", err)
	}
	// Yesterday's overdue plan completed today counts toward today's actual work.
	catchUpReq := validFeedingReq()
	catchUpReq.ExecutionDate = dateDays(-1)
	catchUp, err := svc.CreateFeedingPlan(resID, catchUpReq)
	if err != nil {
		t.Fatalf("create catch-up plan: %v", err)
	}
	if _, err := svc.ExecuteFeedingPlan(catchUp.ID, ExecuteFeedingReq{ExecutedBy: "护理员B"}); err != nil {
		t.Fatalf("execute catch-up plan: %v", err)
	}
	// summary
	summary, err := svc.FeedingSummary()
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if summary.TodayPending != 1 {
		t.Fatalf("expected 1 today pending, got %d", summary.TodayPending)
	}
	if summary.TodayCompleted != 2 {
		t.Fatalf("expected 2 actually completed today, got %d", summary.TodayCompleted)
	}
	if summary.Overdue != 1 {
		t.Fatalf("expected 1 overdue, got %d", summary.Overdue)
	}
	// list by reservation
	page, err := svc.ListReservationFeedingPlans(resID, FeedingPlanFilter{Page: 1, Size: 20})
	if err != nil {
		t.Fatalf("list by reservation: %v", err)
	}
	if page.Total != 4 {
		t.Fatalf("expected 4 plans for reservation, got %d", page.Total)
	}
	// list overdue filter
	op, err := svc.ListFeedingPlans(FeedingPlanFilter{Overdue: true, Page: 1, Size: 20})
	if err != nil {
		t.Fatalf("list overdue: %v", err)
	}
	if op.Total != 1 {
		t.Fatalf("expected 1 overdue via list, got %d", op.Total)
	}
	// audit logs recorded for the executed plan
	apage, _ := svc.ListAuditLogs("feeding_plan", p2.ID, 1, 20)
	if apage.Total < 2 { // create + execute
		t.Fatalf("expected >=2 audit entries for plan, got %d", apage.Total)
	}
	_ = p1
}

func TestFeedingPlan_Validation(t *testing.T) {
	svc := newTestService(t)
	resID := seedCheckedInReservation(t, svc)
	// missing required fields
	_, err := svc.CreateFeedingPlan(resID, FeedingPlanReq{ExecutionDate: "bad", TimeSlot: "", FoodName: "", Amount: "", Assignee: ""})
	if ae, _ := err.(*APIError); ae == nil || ae.Code != 40001 {
		t.Fatalf("expected validation error, got %v", err)
	}
	// get unknown -> 404
	_, err = svc.GetFeedingPlan("nope")
	if ae, ok := err.(*APIError); !ok || ae.Code != 40400 {
		t.Fatalf("expected not found, got %v", err)
	}
}

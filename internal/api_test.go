package internal

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newTestServer(t *testing.T) (*httptest.Server, *Service) {
	t.Helper()
	svc := newTestService(t)
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	ts := httptest.NewServer(RecoverMiddleware(LoggingMiddleware(mux)))
	t.Cleanup(ts.Close)
	return ts, svc
}
func do(t *testing.T, ts *httptest.Server, method, path string, body any) *http.Response {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, ts.URL+path, rdr)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}
func wantStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("%s %s: expected %d, got %d", resp.Request.Method, resp.Request.URL.Path, want, resp.StatusCode)
	}
}
func data(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatalf("decode: %v", err)
	}
	d, _ := m["data"].(map[string]any)
	return d
}
func TestAPI_CreateCustomer_ValidationError(t *testing.T) {
	ts, _ := newTestServer(t)
	resp := do(t, ts, "POST", "/api/customers", map[string]any{"name": "x", "phone": "bad"})
	wantStatus(t, resp, 400)
}
func TestAPI_FullWorkflow(t *testing.T) {
	ts, _ := newTestServer(t)
	// customer + pet
	resp := do(t, ts, "POST", "/api/customers", map[string]any{"name": "李雷", "phone": "13500135000"})
	wantStatus(t, resp, 201)
	custID := data(t, resp)["id"].(string)
	resp = do(t, ts, "POST", "/api/pets", map[string]any{"customer_id": custID, "name": "旺财", "breed": "中华田园犬"})
	wantStatus(t, resp, 201)
	petID := data(t, resp)["id"].(string)
	// room type + room
	resp = do(t, ts, "GET", "/api/room-types?page=1&size=10", nil)
	rtID := data(t, resp)["items"].([]any)[0].(map[string]any)["id"].(string)
	resp = do(t, ts, "GET", "/api/rooms?room_type_id="+rtID, nil)
	roomID := data(t, resp)["items"].([]any)[0].(map[string]any)["id"].(string)
	// reservation with explicit room
	resp = do(t, ts, "POST", "/api/reservations", map[string]any{
		"customer_id": custID, "pet_id": petID, "room_type_id": rtID, "room_id": roomID,
		"check_in_date": dateDays(1), "check_out_date": dateDays(3), "operator": "desk",
	})
	wantStatus(t, resp, 201)
	resID := data(t, resp)["id"].(string)
	past := "2020-01-01T08:00:00Z"
	// confirm + check-in
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/confirm", map[string]any{"operator": "mgr"})
	wantStatus(t, resp, 200)
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/check-in", map[string]any{"room_id": roomID, "handler": "护理员A", "operator": "mgr"})
	wantStatus(t, resp, 200)
	if data(t, resp)["status"] != "checked_in" {
		t.Fatalf("expected checked_in")
	}
	// room now occupied
	rm := data(t, do(t, ts, "GET", "/api/rooms/"+roomID, nil))
	if rm["status"] != "occupied" {
		t.Fatalf("expected room occupied, got %v", rm["status"])
	}
	// care record (feeding) ok
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/care-records", map[string]any{
		"type": "feeding", "content": "干粮50g", "recorded_by": "护理员A", "recorded_at": past,
	})
	wantStatus(t, resp, 201)
	// medication without content -> 400
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/care-records", map[string]any{
		"type": "medication", "content": "", "recorded_by": "护理员A", "recorded_at": past,
	})
	wantStatus(t, resp, 400)
	// future recorded_at -> 400
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/care-records", map[string]any{
		"type": "observation", "content": "精神良好", "recorded_by": "护理员A", "recorded_at": "2099-01-01T08:00:00Z",
	})
	wantStatus(t, resp, 400)
	// in-store has 1 pet
	resp = do(t, ts, "GET", "/api/stats/in-store", nil)
	if data(t, resp)["total"].(float64) != 1 {
		t.Fatalf("expected 1 in-store")
	}

	// check-out requires health notes
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/check-out", map[string]any{"operator": "mgr"})
	wantStatus(t, resp, 400)
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/check-out", map[string]any{"health_notes": "一切正常", "operator": "mgr"})
	wantStatus(t, resp, 200)
	if data(t, resp)["status"] != "checked_out" {
		t.Fatalf("expected checked_out")
	}

	// room released
	rm = data(t, do(t, ts, "GET", "/api/rooms/"+roomID, nil))
	if rm["status"] != "available" {
		t.Fatalf("expected room available after checkout, got %v", rm["status"])
	}

	// terminal status: cannot check-in or cancel again
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/check-in", map[string]any{"room_id": roomID, "handler": "x", "operator": "y"})
	wantStatus(t, resp, 409)
	resp = do(t, ts, "POST", "/api/reservations/"+resID+"/cancel", map[string]any{"reason": "t", "operator": "y"})
	wantStatus(t, resp, 409)

	// audit logs recorded
	resp = do(t, ts, "GET", "/api/audit-logs?entity_type=reservation&entity_id="+resID, nil)
	if data(t, resp)["total"].(float64) < 4 {
		t.Fatalf("expected >=4 audit entries")
	}
}

func TestAPI_CancelRequiresReason(t *testing.T) {
	ts, svc := newTestServer(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	r, _ := svc.CreateReservation(ReservationReq{CustomerID: cust, PetID: pet, RoomTypeID: rt, CheckInDate: dateDays(1), CheckOutDate: dateDays(2)})
	wantStatus(t, do(t, ts, "POST", "/api/reservations/"+r.ID+"/cancel", map[string]any{"reason": "", "operator": "x"}), 400)
	wantStatus(t, do(t, ts, "POST", "/api/reservations/"+r.ID+"/cancel", map[string]any{"reason": "主人改期", "operator": "x"}), 200)
}

func TestAPI_RoomUtilization(t *testing.T) {
	ts, _ := newTestServer(t)
	resp := do(t, ts, "GET", "/api/stats/room-utilization?days=7", nil)
	wantStatus(t, resp, 200)
	d := data(t, resp)
	if d["days"].(float64) != 7 {
		t.Fatalf("expected 7 days, got %v", d["days"])
	}
	if len(d["items"].([]any)) != 7 {
		t.Fatalf("expected 7 day entries")
	}
}

func TestAPI_PaginationAndSort(t *testing.T) {
	ts, _ := newTestServer(t)
	do(t, ts, "POST", "/api/customers", map[string]any{"name": "A", "phone": "13100131000"})
	do(t, ts, "POST", "/api/customers", map[string]any{"name": "B", "phone": "13100131001"})
	d := data(t, do(t, ts, "GET", "/api/customers?page=1&size=1", nil))
	if d["total"].(float64) < 2 {
		t.Fatalf("expected total>=2, got %v", d["total"])
	}
	if len(d["items"].([]any)) != 1 {
		t.Fatalf("expected page size 1")
	}
}

func TestAPI_ReservationFilters(t *testing.T) {
	ts, svc := newTestServer(t)
	cust, pet, rt, _ := seedCustomerPet(t, svc)
	svc.CreateReservation(ReservationReq{CustomerID: cust, PetID: pet, RoomTypeID: rt, CheckInDate: dateDays(2), CheckOutDate: dateDays(4)})
	d := data(t, do(t, ts, "GET", "/api/reservations?customer_id="+cust+"&status=pending", nil))
	if d["total"].(float64) != 1 {
		t.Fatalf("expected 1 reservation, got %v", d["total"])
	}
}

func TestAPI_NotFound(t *testing.T) {
	ts, _ := newTestServer(t)
	wantStatus(t, do(t, ts, "GET", "/api/customers/nonexistent", nil), 404)
}

// ----- Maintenance API tests (iteration 3) -----

func TestAPI_MaintenanceFullWorkflow(t *testing.T) {
	ts, _ := newTestServer(t)
	// resolve a seeded room
	resp := do(t, ts, "GET", "/api/room-types?page=1&size=10", nil)
	rtID := data(t, resp)["items"].([]any)[0].(map[string]any)["id"].(string)
	resp = do(t, ts, "GET", "/api/rooms?room_type_id="+rtID, nil)
	roomID := data(t, resp)["items"].([]any)[0].(map[string]any)["id"].(string)

	// create maintenance (scheduled)
	resp = do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"room_id": roomID, "maintenance_type": "disinfection",
		"planned_start": dateRFC(3, 8), "planned_end": dateRFC(3, 10),
		"assignee": "保洁A", "description": "全面消毒", "operator": "mgr",
	})
	wantStatus(t, resp, 201)
	m := data(t, resp)
	if m["status"] != "scheduled" {
		t.Fatalf("expected scheduled, got %v", m["status"])
	}
	mID := m["id"].(string)

	// detail
	resp = do(t, ts, "GET", "/api/room-maintenance/"+mID, nil)
	wantStatus(t, resp, 200)
	if data(t, resp)["id"] != mID {
		t.Fatalf("detail id mismatch")
	}

	// modify (still scheduled) — change type to repair
	resp = do(t, ts, "PUT", "/api/room-maintenance/"+mID, map[string]any{
		"room_id": roomID, "maintenance_type": "repair",
		"planned_start": dateRFC(3, 8), "planned_end": dateRFC(3, 10),
		"assignee": "维修B", "operator": "mgr",
	})
	wantStatus(t, resp, 200)
	if data(t, resp)["maintenance_type"] != "repair" {
		t.Fatalf("expected repair, got %v", data(t, resp)["maintenance_type"])
	}

	// start -> room maintenance
	resp = do(t, ts, "POST", "/api/room-maintenance/"+mID+"/start", map[string]any{"operator": "mgr"})
	wantStatus(t, resp, 200)
	if data(t, resp)["status"] != "in_progress" {
		t.Fatalf("expected in_progress, got %v", data(t, resp)["status"])
	}
	rm := data(t, do(t, ts, "GET", "/api/rooms/"+roomID, nil))
	if rm["status"] != "maintenance" {
		t.Fatalf("expected room maintenance, got %v", rm["status"])
	}

	// cannot modify in-progress maintenance
	wantStatus(t, do(t, ts, "PUT", "/api/room-maintenance/"+mID, map[string]any{
		"room_id": roomID, "maintenance_type": "cleaning",
		"planned_start": dateRFC(3, 8), "planned_end": dateRFC(3, 10),
	}), 409)

	// complete -> room released
	resp = do(t, ts, "POST", "/api/room-maintenance/"+mID+"/complete", map[string]any{
		"completion_notes": "已完成", "operator": "mgr",
	})
	wantStatus(t, resp, 200)
	if data(t, resp)["status"] != "completed" {
		t.Fatalf("expected completed, got %v", data(t, resp)["status"])
	}
	rm = data(t, do(t, ts, "GET", "/api/rooms/"+roomID, nil))
	if rm["status"] != "available" {
		t.Fatalf("expected room available after complete, got %v", rm["status"])
	}

	// terminal: cannot cancel completed
	wantStatus(t, do(t, ts, "POST", "/api/room-maintenance/"+mID+"/cancel", map[string]any{"operator": "mgr"}), 409)

	// audit logs recorded for the maintenance order
	resp = do(t, ts, "GET", "/api/audit-logs?entity_type=room_maintenance&entity_id="+mID, nil)
	if data(t, resp)["total"].(float64) < 3 {
		t.Fatalf("expected >=3 audit entries, got %v", data(t, resp)["total"])
	}
}

func TestAPI_MaintenanceValidationErrors(t *testing.T) {
	ts, _ := newTestServer(t)
	resp := do(t, ts, "GET", "/api/room-types?page=1&size=10", nil)
	rtID := data(t, resp)["items"].([]any)[0].(map[string]any)["id"].(string)
	resp = do(t, ts, "GET", "/api/rooms?room_type_id="+rtID, nil)
	roomID := data(t, resp)["items"].([]any)[0].(map[string]any)["id"].(string)

	// bad maintenance type -> 400
	wantStatus(t, do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"room_id": roomID, "maintenance_type": "painting",
		"planned_start": dateRFC(2, 8), "planned_end": dateRFC(2, 10),
	}), 400)
	// end not after start -> 400
	wantStatus(t, do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"room_id": roomID, "maintenance_type": "cleaning",
		"planned_start": dateRFC(2, 10), "planned_end": dateRFC(2, 8),
	}), 400)
	// missing room -> 400
	wantStatus(t, do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"maintenance_type": "cleaning",
		"planned_start":    dateRFC(2, 8), "planned_end": dateRFC(2, 10),
	}), 400)
	// nonexistent maintenance -> 404
	wantStatus(t, do(t, ts, "GET", "/api/room-maintenance/nonexistent", nil), 404)
}

func TestAPI_MaintenanceOverlapWithReservation(t *testing.T) {
	ts, svc := newTestServer(t)
	cust, pet, rt, room := seedCustomerPet(t, svc)
	// confirmed reservation on day 2..4
	r, _ := svc.CreateReservation(ReservationReq{CustomerID: cust, PetID: pet, RoomTypeID: rt, RoomID: room, CheckInDate: dateDays(2), CheckOutDate: dateDays(4)})
	svc.ConfirmReservation(r.ID, ConfirmReq{Operator: "mgr"})
	// maintenance inside the stay -> 409
	wantStatus(t, do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"room_id": room, "maintenance_type": "cleaning",
		"planned_start": dateRFC(3, 8), "planned_end": dateRFC(3, 10),
		"operator": "mgr",
	}), 409)
	// maintenance after the stay -> 201
	wantStatus(t, do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"room_id": room, "maintenance_type": "cleaning",
		"planned_start": dateRFC(5, 8), "planned_end": dateRFC(5, 10),
		"operator": "mgr",
	}), 201)
}

func TestAPI_MaintenanceListAndStats(t *testing.T) {
	ts, svc := newTestServer(t)
	_, _, _, room := seedCustomerPet(t, svc)
	// create two maintenance orders
	do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"room_id": room, "maintenance_type": "cleaning",
		"planned_start": dateRFC(5, 8), "planned_end": dateRFC(5, 9), "operator": "mgr",
	})
	m2 := data(t, do(t, ts, "POST", "/api/room-maintenance", map[string]any{
		"room_id": room, "maintenance_type": "repair",
		"planned_start": dateRFC(6, 8), "planned_end": dateRFC(6, 9), "operator": "mgr",
	}))
	// list with type filter
	d := data(t, do(t, ts, "GET", "/api/room-maintenance?maintenance_type=repair", nil))
	if d["total"].(float64) != 1 {
		t.Fatalf("expected 1 repair, got %v", d["total"])
	}
	// list all for room
	d = data(t, do(t, ts, "GET", "/api/room-maintenance?room_id="+room, nil))
	if d["total"].(float64) != 2 {
		t.Fatalf("expected 2 for room, got %v", d["total"])
	}
	// start one and check summary
	do(t, ts, "POST", "/api/room-maintenance/"+m2["id"].(string)+"/start", map[string]any{"operator": "mgr"})
	d = data(t, do(t, ts, "GET", "/api/stats/maintenance-summary", nil))
	if d["pending"].(float64) != 2 { // 1 scheduled + 1 in_progress
		t.Fatalf("expected pending=2, got %v", d["pending"])
	}
	if d["in_progress"].(float64) != 1 {
		t.Fatalf("expected in_progress=1, got %v", d["in_progress"])
	}
	d = data(t, do(t, ts, "GET", "/api/stats/maintenance-pending", nil))
	if d["pending"].(float64) != 2 {
		t.Fatalf("expected pending count 2, got %v", d["pending"])
	}
}

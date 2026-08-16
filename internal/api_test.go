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

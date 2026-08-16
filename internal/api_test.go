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
	// issue the three required health credentials so reservation creation passes
	for _, typ := range []string{"vaccine", "deworming", "health_check"} {
		resp = do(t, ts, "POST", "/api/health-credentials", map[string]any{
			"pet_id": petID, "type": typ, "number": typ + "-001", "issuer": "市动物医院",
			"attachment_url": "https://cdn.example.com/" + typ + ".pdf",
			"issued_at":      dateDays(-30), "expires_at": dateDays(60), "operator": "vet",
		})
		wantStatus(t, resp, 201)
	}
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
	seedPetHealth(t, svc, pet)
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
	seedPetHealth(t, svc, pet)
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

// TestAPI_HealthCredentials covers the REST surface: create, get, list filter,
// update, void, duplicate-number conflict and the reservation compliance gate.
func TestAPI_HealthCredentials(t *testing.T) {
	ts, _ := newTestServer(t)
	// customer + pet
	resp := do(t, ts, "POST", "/api/customers", map[string]any{"name": "孙九", "phone": "13500555000"})
	wantStatus(t, resp, 201)
	custID := data(t, resp)["id"].(string)
	resp = do(t, ts, "POST", "/api/pets", map[string]any{"customer_id": custID, "name": "大黄", "breed": "哈士奇"})
	wantStatus(t, resp, 201)
	petID := data(t, resp)["id"].(string)

	// create a vaccine credential
	resp = do(t, ts, "POST", "/api/health-credentials", map[string]any{
		"pet_id": petID, "type": "vaccine", "number": "VAX-API-001", "issuer": "市动物医院",
		"attachment_url": "https://cdn.example.com/vax-api-001.pdf",
		"issued_at":      dateDays(-5), "expires_at": dateDays(40), "note": "狂犬", "operator": "vet",
	})
	wantStatus(t, resp, 201)
	hc := data(t, resp)
	hcID := hc["id"].(string)
	if hc["status"] != "active" {
		t.Fatalf("expected active, got %v", hc["status"])
	}
	if hc["issuer"] != "市动物医院" {
		t.Fatalf("unexpected issuer: %v", hc["issuer"])
	}
	if hc["attachment_url"] != "https://cdn.example.com/vax-api-001.pdf" {
		t.Fatalf("unexpected attachment_url: %v", hc["attachment_url"])
	}

	// missing issuer -> 400
	resp = do(t, ts, "POST", "/api/health-credentials", map[string]any{
		"pet_id": petID, "type": "deworming", "number": "NO-ISSUER",
		"issued_at": dateDays(-5), "expires_at": dateDays(40),
	})
	wantStatus(t, resp, 400)
	// invalid attachment_url -> 400
	resp = do(t, ts, "POST", "/api/health-credentials", map[string]any{
		"pet_id": petID, "type": "deworming", "number": "BAD-URL", "issuer": "市动物医院",
		"attachment_url": "ftp://example.com/x.pdf",
		"issued_at":      dateDays(-5), "expires_at": dateDays(40),
	})
	wantStatus(t, resp, 400)

	// duplicate number -> 409
	resp = do(t, ts, "POST", "/api/health-credentials", map[string]any{
		"pet_id": petID, "type": "deworming", "number": "VAX-API-001", "issuer": "市动物医院",
		"issued_at": dateDays(-5), "expires_at": dateDays(40),
	})
	wantStatus(t, resp, 409)

	// get
	resp = do(t, ts, "GET", "/api/health-credentials/"+hcID, nil)
	wantStatus(t, resp, 200)
	got := data(t, resp)
	if got["number"] != "VAX-API-001" || got["issuer"] != "市动物医院" || got["attachment_url"] != "https://cdn.example.com/vax-api-001.pdf" {
		t.Fatalf("unexpected credential: %v", got)
	}

	// list filter by pet + type
	resp = do(t, ts, "GET", "/api/health-credentials?pet_id="+petID+"&type=vaccine", nil)
	wantStatus(t, resp, 200)
	if data(t, resp)["total"].(float64) != 1 {
		t.Fatalf("expected 1 vaccine credential, got %v", data(t, resp)["total"])
	}

	// update note + issuer + attachment
	resp = do(t, ts, "PUT", "/api/health-credentials/"+hcID, map[string]any{
		"pet_id": petID, "type": "vaccine", "number": "VAX-API-001", "issuer": "区防疫站",
		"attachment_url": "https://cdn.example.com/vax-api-001-v2.pdf",
		"issued_at":      dateDays(-5), "expires_at": dateDays(60), "note": "狂犬加强", "operator": "vet",
	})
	wantStatus(t, resp, 200)
	upd := data(t, resp)
	if upd["expires_at"] != dateDays(60) {
		t.Fatalf("update did not apply: %v", upd["expires_at"])
	}
	if upd["issuer"] != "区防疫站" || upd["attachment_url"] != "https://cdn.example.com/vax-api-001-v2.pdf" {
		t.Fatalf("update did not apply issuer/attachment: %v", upd)
	}

	// void requires a reason
	resp = do(t, ts, "POST", "/api/health-credentials/"+hcID+"/void", map[string]any{"reason": "", "operator": "mgr"})
	wantStatus(t, resp, 400)
	resp = do(t, ts, "POST", "/api/health-credentials/"+hcID+"/void", map[string]any{"reason": "录入错误", "operator": "mgr"})
	wantStatus(t, resp, 200)
	if data(t, resp)["status"] != "voided" {
		t.Fatalf("expected voided, got %v", data(t, resp)["status"])
	}

	// reservation without all three credentials -> 409
	rt := data(t, do(t, ts, "GET", "/api/room-types?page=1&size=10", nil))["items"].([]any)[0].(map[string]any)["id"].(string)
	resp = do(t, ts, "POST", "/api/reservations", map[string]any{
		"customer_id": custID, "pet_id": petID, "room_type_id": rt,
		"check_in_date": dateDays(2), "check_out_date": dateDays(5), "operator": "desk",
	})
	wantStatus(t, resp, 409)
}

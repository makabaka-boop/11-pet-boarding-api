package internal

import (
	"net/http"
)

type statusReq struct {
	Status string `json:"status"`
}

// Handler binds HTTP endpoints to service methods.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// ---- generic handler helpers (cut the decode→call→write boilerplate) ----

func createHandler[Req, Res any](svc *Service, w http.ResponseWriter, r *http.Request, fn func(Req) (Res, error)) {
	req, ae := decode[Req](r)
	if ae != nil {
		writeErr(w, r, ae)
		return
	}
	res, err := fn(req)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	created(w, res, r)
}

func updateHandler[Req, Res any](svc *Service, w http.ResponseWriter, r *http.Request, fn func(string, Req) (Res, error)) {
	req, ae := decode[Req](r)
	if ae != nil {
		writeErr(w, r, ae)
		return
	}
	res, err := fn(r.PathValue("id"), req)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, res, r)
}

func createChildHandler[Req, Res any](svc *Service, w http.ResponseWriter, r *http.Request, fn func(string, Req) (Res, error)) {
	req, ae := decode[Req](r)
	if ae != nil {
		writeErr(w, r, ae)
		return
	}
	res, err := fn(r.PathValue("id"), req)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	created(w, res, r)
}

func getHandler[Res any](svc *Service, w http.ResponseWriter, r *http.Request, fn func(string) (Res, error)) {
	res, err := fn(r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, res, r)
}

func archiveHandler(svc *Service, w http.ResponseWriter, r *http.Request, fn func(string) error) {
	if err := fn(r.PathValue("id")); err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, map[string]any{"archived": true}, r)
}

func statusHandler(svc *Service, w http.ResponseWriter, r *http.Request, fn func(string, string) error) {
	req, ae := decode[statusReq](r)
	if ae != nil {
		writeErr(w, r, ae)
		return
	}
	if err := fn(r.PathValue("id"), req.Status); err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, map[string]any{"status": "updated"}, r)
}

// RegisterRoutes wires every endpoint onto the given ServeMux using Go 1.22+
// method-and-pattern routing.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	s := h.svc
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)

	// Customers
	mux.HandleFunc("POST /api/customers", func(w http.ResponseWriter, r *http.Request) { createHandler(s, w, r, s.CreateCustomer) })
	mux.HandleFunc("GET /api/customers", h.listCustomers)
	mux.HandleFunc("GET /api/customers/{id}", func(w http.ResponseWriter, r *http.Request) { getHandler(s, w, r, s.GetCustomer) })
	mux.HandleFunc("PUT /api/customers/{id}", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.UpdateCustomer) })
	mux.HandleFunc("DELETE /api/customers/{id}", func(w http.ResponseWriter, r *http.Request) { archiveHandler(s, w, r, s.ArchiveCustomer) })
	mux.HandleFunc("PATCH /api/customers/{id}/status", func(w http.ResponseWriter, r *http.Request) { statusHandler(s, w, r, s.SetCustomerStatus) })

	// Pets
	mux.HandleFunc("POST /api/pets", func(w http.ResponseWriter, r *http.Request) { createHandler(s, w, r, s.CreatePet) })
	mux.HandleFunc("GET /api/pets", h.listPets)
	mux.HandleFunc("GET /api/pets/{id}", func(w http.ResponseWriter, r *http.Request) { getHandler(s, w, r, s.GetPet) })
	mux.HandleFunc("PUT /api/pets/{id}", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.UpdatePet) })
	mux.HandleFunc("DELETE /api/pets/{id}", func(w http.ResponseWriter, r *http.Request) { archiveHandler(s, w, r, s.ArchivePet) })
	mux.HandleFunc("PATCH /api/pets/{id}/status", func(w http.ResponseWriter, r *http.Request) { statusHandler(s, w, r, s.SetPetStatus) })

	// Room types
	mux.HandleFunc("POST /api/room-types", func(w http.ResponseWriter, r *http.Request) { createHandler(s, w, r, s.CreateRoomType) })
	mux.HandleFunc("GET /api/room-types", h.listRoomTypes)
	mux.HandleFunc("GET /api/room-types/{id}", func(w http.ResponseWriter, r *http.Request) { getHandler(s, w, r, s.GetRoomType) })
	mux.HandleFunc("PUT /api/room-types/{id}", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.UpdateRoomType) })
	mux.HandleFunc("DELETE /api/room-types/{id}", func(w http.ResponseWriter, r *http.Request) { archiveHandler(s, w, r, s.ArchiveRoomType) })

	// Rooms
	mux.HandleFunc("POST /api/rooms", func(w http.ResponseWriter, r *http.Request) { createHandler(s, w, r, s.CreateRoom) })
	mux.HandleFunc("GET /api/rooms", h.listRooms)
	mux.HandleFunc("GET /api/rooms/{id}", func(w http.ResponseWriter, r *http.Request) { getHandler(s, w, r, s.GetRoom) })
	mux.HandleFunc("PUT /api/rooms/{id}", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.UpdateRoom) })
	mux.HandleFunc("DELETE /api/rooms/{id}", func(w http.ResponseWriter, r *http.Request) { archiveHandler(s, w, r, s.ArchiveRoom) })

	// Reservations
	mux.HandleFunc("POST /api/reservations", func(w http.ResponseWriter, r *http.Request) { createHandler(s, w, r, s.CreateReservation) })
	mux.HandleFunc("GET /api/reservations", h.listReservations)
	mux.HandleFunc("GET /api/reservations/{id}", func(w http.ResponseWriter, r *http.Request) { getHandler(s, w, r, s.GetReservation) })
	mux.HandleFunc("PUT /api/reservations/{id}", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.UpdateReservation) })
	mux.HandleFunc("DELETE /api/reservations/{id}", func(w http.ResponseWriter, r *http.Request) { archiveHandler(s, w, r, s.ArchiveReservation) })
	mux.HandleFunc("POST /api/reservations/{id}/confirm", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.ConfirmReservation) })
	mux.HandleFunc("POST /api/reservations/{id}/check-in", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.CheckInReservation) })
	mux.HandleFunc("POST /api/reservations/{id}/check-out", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.CheckOutReservation) })
	mux.HandleFunc("POST /api/reservations/{id}/cancel", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.CancelReservation) })

	// Care records
	mux.HandleFunc("POST /api/reservations/{id}/care-records", func(w http.ResponseWriter, r *http.Request) { createChildHandler(s, w, r, s.CreateCareRecord) })
	mux.HandleFunc("GET /api/reservations/{id}/care-records", h.listCareRecords)
	mux.HandleFunc("GET /api/care-records/{id}", func(w http.ResponseWriter, r *http.Request) { getHandler(s, w, r, s.GetCareRecord) })
	mux.HandleFunc("DELETE /api/care-records/{id}", func(w http.ResponseWriter, r *http.Request) { archiveHandler(s, w, r, s.ArchiveCareRecord) })

	// Room maintenance orders
	mux.HandleFunc("POST /api/room-maintenance", func(w http.ResponseWriter, r *http.Request) { createHandler(s, w, r, s.CreateMaintenance) })
	mux.HandleFunc("GET /api/room-maintenance", h.listMaintenance)
	mux.HandleFunc("GET /api/room-maintenance/{id}", func(w http.ResponseWriter, r *http.Request) { getHandler(s, w, r, s.GetMaintenance) })
	mux.HandleFunc("PUT /api/room-maintenance/{id}", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.UpdateMaintenance) })
	mux.HandleFunc("POST /api/room-maintenance/{id}/start", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.StartMaintenance) })
	mux.HandleFunc("POST /api/room-maintenance/{id}/complete", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.CompleteMaintenance) })
	mux.HandleFunc("POST /api/room-maintenance/{id}/cancel", func(w http.ResponseWriter, r *http.Request) { updateHandler(s, w, r, s.CancelMaintenance) })

	// Stats
	mux.HandleFunc("GET /api/stats/today-check-ins", h.todayCheckIns)
	mux.HandleFunc("GET /api/stats/today-check-outs", h.todayCheckOuts)
	mux.HandleFunc("GET /api/stats/in-store", h.inStorePets)
	mux.HandleFunc("GET /api/stats/room-utilization", h.roomUtilization)
	mux.HandleFunc("GET /api/stats/today-maintenance", h.todayMaintenance)
	mux.HandleFunc("GET /api/stats/maintenance-summary", h.maintenanceSummary)
	mux.HandleFunc("GET /api/stats/maintenance-pending", h.maintenancePending)

	// Audit
	mux.HandleFunc("GET /api/audit-logs", h.listAuditLogs)
}

// ---------- Health ----------

func (h *Handler) healthz(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{"status": "up"}, r)
}

func (h *Handler) readyz(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.PingDB(); err != nil {
		writeErr(w, r, Internal("database not ready: "+err.Error()))
		return
	}
	ok(w, map[string]any{"status": "ready", "database": "ok"}, r)
}

// ---------- List / stats handlers ----------

func (h *Handler) listCustomers(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.ListCustomers(CustomerFilter{
		Keyword: queryStr(r, "keyword", ""), Status: queryStr(r, "status", ""),
		Page: queryInt(r, "page", 1), Size: queryInt(r, "size", 20),
	})
	writePage(w, r, page, err)
}

func (h *Handler) listPets(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.ListPets(PetFilter{
		CustomerID: queryStr(r, "customer_id", ""), Status: queryStr(r, "status", ""),
		Keyword: queryStr(r, "keyword", ""), Page: queryInt(r, "page", 1), Size: queryInt(r, "size", 20),
	})
	writePage(w, r, page, err)
}

func (h *Handler) listRoomTypes(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.ListRoomTypes(RoomTypeFilter{Status: queryStr(r, "status", ""), Page: queryInt(r, "page", 1), Size: queryInt(r, "size", 20)})
	writePage(w, r, page, err)
}

func (h *Handler) listRooms(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.ListRooms(RoomFilter{
		RoomTypeID: queryStr(r, "room_type_id", ""), Status: queryStr(r, "status", ""),
		Page: queryInt(r, "page", 1), Size: queryInt(r, "size", 20),
	})
	writePage(w, r, page, err)
}

func (h *Handler) listReservations(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.ListReservations(ReservationFilter{
		CustomerID: queryStr(r, "customer_id", ""), PetID: queryStr(r, "pet_id", ""),
		CheckInDate: queryStr(r, "check_in_date", ""), Status: queryStr(r, "status", ""),
		RoomTypeID: queryStr(r, "room_type_id", ""), Sort: queryStr(r, "sort", "created_at:desc"),
		Page: queryInt(r, "page", 1), Size: queryInt(r, "size", 20),
	})
	writePage(w, r, page, err)
}

func (h *Handler) listCareRecords(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.ListCareRecords(r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, map[string]any{"items": items, "total": len(items)}, r)
}

func (h *Handler) todayCheckIns(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.TodayCheckIns()
	writePage(w, r, page, err)
}

func (h *Handler) todayCheckOuts(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.TodayCheckOuts()
	writePage(w, r, page, err)
}

func (h *Handler) inStorePets(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.InStorePets()
	writePage(w, r, page, err)
}

func (h *Handler) roomUtilization(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.RoomUtilization(queryInt(r, "days", 7))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, map[string]any{"days": len(res), "items": res}, r)
}

func (h *Handler) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.ListAuditLogs(queryStr(r, "entity_type", ""), queryStr(r, "entity_id", ""), queryInt(r, "page", 1), queryInt(r, "size", 20))
	writePage(w, r, page, err)
}

func (h *Handler) listMaintenance(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.ListMaintenance(MaintenanceFilter{
		RoomID:          queryStr(r, "room_id", ""),
		Status:          queryStr(r, "status", ""),
		MaintenanceType: queryStr(r, "maintenance_type", ""),
		Assignee:        queryStr(r, "assignee", ""),
		Date:            queryStr(r, "date", ""),
		Sort:            queryStr(r, "sort", "created_at:desc"),
		Page:            queryInt(r, "page", 1),
		Size:            queryInt(r, "size", 20),
	})
	writePage(w, r, page, err)
}

func (h *Handler) todayMaintenance(w http.ResponseWriter, r *http.Request) {
	page, err := h.svc.TodayMaintenance()
	writePage(w, r, page, err)
}

func (h *Handler) maintenanceSummary(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.MaintenanceSummary()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, res, r)
}

func (h *Handler) maintenancePending(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.MaintenancePendingCount()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, map[string]any{"pending": n}, r)
}

func writePage(w http.ResponseWriter, r *http.Request, page *Page, err error) {
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ok(w, page, r)
}

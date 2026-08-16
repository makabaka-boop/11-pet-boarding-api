package internal

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Feeding plans (iteration 2).
//
// A feeding plan is a daily feeding schedule attached to a confirmed or
// checked-in reservation. It starts pending, becomes completed once executed
// or cancelled if abandoned. Status transitions (execute / cancel) and the
// execution write run inside a single transaction so a plan can never be
// completed twice, and every status change is recorded in audit_logs.

// feedingPlanSelect is the base query with reservation→pet/customer joins so
// list/detail responses can show the owning pet and customer without extra
// round-trips.
const feedingPlanSelect = `SELECT fp.id,fp.reservation_id,fp.execution_date,fp.time_slot,fp.food_name,fp.amount,
fp.notes,fp.assignee,fp.status,fp.completed_at,fp.executed_by,fp.remarks,fp.created_at,fp.updated_at,fp.deleted_at,
p.name,c.name
FROM feeding_plans fp
LEFT JOIN reservations r ON r.id=fp.reservation_id
LEFT JOIN pets p ON p.id=r.pet_id
LEFT JOIN customers c ON c.id=r.customer_id`

// FeedingPlanFilter holds the list/query parameters for feeding plans.
type FeedingPlanFilter struct {
	ReservationID string
	Status        string
	ExecutionDate string
	Assignee      string
	Overdue       bool // execution_date < today AND status=pending
	Page          int
	Size          int
}

// FeedingSummary is the daily statistics payload: today's pending, today's
// completed and overdue (still pending) plan counts.
type FeedingSummary struct {
	Date           string `json:"date"`
	TodayPending   int64  `json:"today_pending"`
	TodayCompleted int64  `json:"today_completed"`
	Overdue        int64  `json:"overdue"`
}

// CreateFeedingPlan creates a daily feeding plan for a confirmed or checked-in
// reservation. Only active (non-terminal) reservations may receive plans.
func (svc *Service) CreateFeedingPlan(reservationID string, req FeedingPlanReq) (*FeedingPlan, error) {
	cur, err := svc.GetReservation(reservationID)
	if err != nil {
		return nil, err
	}
	if cur.Status != StatusConfirmed && cur.Status != StatusCheckedIn {
		return nil, Conflict(fmt.Sprintf("feeding plans require a confirmed or checked-in reservation (got '%s')", cur.Status))
	}
	if err := validateFeedingPlan(req, ""); err != nil {
		return nil, err
	}
	// The execution date must fall within the reservation's stay; a plan before
	// check-in or after check-out is invalid and would pollute daily statistics.
	if !feedingPlanDateInRange(trimAll(req.ExecutionDate), cur.CheckInDate, cur.CheckOutDate) {
		return nil, Conflict(fmt.Sprintf("execution_date %s must fall within the reservation stay %s..%s", trimAll(req.ExecutionDate), cur.CheckInDate, cur.CheckOutDate))
	}
	now := nowTS()
	fp := &FeedingPlan{
		ID: newID(), ReservationID: reservationID,
		ExecutionDate: trimAll(req.ExecutionDate), TimeSlot: trimAll(req.TimeSlot),
		FoodName: trimAll(req.FoodName), Amount: trimAll(req.Amount), Notes: trimAll(req.Notes),
		Assignee: trimAll(req.Assignee), Status: PlanStatusPending, CreatedAt: now, UpdatedAt: now,
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO feeding_plans(id,reservation_id,execution_date,time_slot,food_name,amount,notes,assignee,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		fp.ID, fp.ReservationID, fp.ExecutionDate, fp.TimeSlot, fp.FoodName, fp.Amount, fp.Notes, fp.Assignee, fp.Status, fp.CreatedAt, fp.UpdatedAt); err != nil {
		return nil, Errf("create feeding plan: %v", err)
	}
	if err := audit(tx, "feeding_plan", fp.ID, "create", "status="+fp.Status+" date="+fp.ExecutionDate, trimAll(req.Operator)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return fp, nil
}

// GetFeedingPlan returns one non-archived feeding plan.
func (svc *Service) GetFeedingPlan(id string) (*FeedingPlan, error) {
	fp, err := svc.scanFeedingPlan(svc.db.QueryRow(feedingPlanSelect+` WHERE fp.id=? AND fp.deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("feeding_plan", id)
	}
	if err != nil {
		return nil, Errf("get feeding plan: %v", err)
	}
	return fp, nil
}

// ListFeedingPlans returns a page of feeding plans matching the filter.
func (svc *Service) ListFeedingPlans(f FeedingPlanFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	where, args := buildFeedingWhere(f, "fp")
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM feeding_plans fp WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count feeding plans: %v", err)
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(feedingPlanSelect+" WHERE "+w+" ORDER BY fp.execution_date DESC, fp.created_at DESC LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		return nil, Errf("list feeding plans: %v", err)
	}
	defer rows.Close()
	items := []*FeedingPlan{}
	for rows.Next() {
		fp, err := svc.scanFeedingPlan(rows)
		if err != nil {
			return nil, Errf("scan feeding plan: %v", err)
		}
		items = append(items, fp)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

// ListReservationFeedingPlans lists plans for one reservation (按预约查看),
// paginated, optionally filtered by status.
func (svc *Service) ListReservationFeedingPlans(reservationID string, f FeedingPlanFilter) (*Page, error) {
	// Verify the reservation exists (404 if not) before listing its plans.
	if _, err := svc.GetReservation(reservationID); err != nil {
		return nil, err
	}
	f.ReservationID = reservationID
	return svc.ListFeedingPlans(f)
}

// UpdateFeedingPlan modifies a pending plan. Completed or cancelled plans are
// immutable so their execution history can never be overwritten.
func (svc *Service) UpdateFeedingPlan(id string, req FeedingPlanReq) (*FeedingPlan, error) {
	cur, err := svc.GetFeedingPlan(id)
	if err != nil {
		return nil, err
	}
	if cur.Status != PlanStatusPending {
		return nil, Conflict(fmt.Sprintf("cannot modify a feeding plan in status '%s'", cur.Status))
	}
	if err := validateFeedingPlan(req, id); err != nil {
		return nil, err
	}
	// Re-check the reservation and require the new execution date to remain
	// within the stay, so a pending plan cannot be moved outside the interval.
	resv, err := svc.GetReservation(cur.ReservationID)
	if err != nil {
		return nil, err
	}
	if !feedingPlanDateInRange(trimAll(req.ExecutionDate), resv.CheckInDate, resv.CheckOutDate) {
		return nil, Conflict(fmt.Sprintf("execution_date %s must fall within the reservation stay %s..%s", trimAll(req.ExecutionDate), resv.CheckInDate, resv.CheckOutDate))
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	// Guard against a concurrent execute/cancel: only update while still pending.
	res, err := tx.Exec(`UPDATE feeding_plans SET execution_date=?,time_slot=?,food_name=?,amount=?,notes=?,assignee=?,updated_at=? WHERE id=? AND status=? AND deleted_at IS NULL`,
		trimAll(req.ExecutionDate), trimAll(req.TimeSlot), trimAll(req.FoodName), trimAll(req.Amount),
		trimAll(req.Notes), trimAll(req.Assignee), nowTS(), id, PlanStatusPending)
	if err != nil {
		return nil, Errf("update feeding plan: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, Conflict("feeding plan is no longer pending and cannot be modified")
	}
	if err := audit(tx, "feeding_plan", id, "update", "fields updated", trimAll(req.Operator)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return svc.GetFeedingPlan(id)
}

// CancelFeedingPlan cancels a pending feeding plan and writes an audit entry.
func (svc *Service) CancelFeedingPlan(id string, req CancelFeedingReq) (*FeedingPlan, error) {
	return svc.feedingTransition(id, PlanStatusPending, PlanStatusCancelled, "cancel",
		"reason="+trimAll(req.Reason), trimAll(req.Operator), func(tx *sql.Tx) error {
			res, err := tx.Exec(`UPDATE feeding_plans SET status=?,updated_at=? WHERE id=? AND status=? AND deleted_at IS NULL`,
				PlanStatusCancelled, nowTS(), id, PlanStatusPending)
			if err != nil {
				return Errf("cancel feeding plan: %v", err)
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return Conflict("feeding plan is no longer pending and cannot be cancelled")
			}
			return nil
		})
}

// ExecuteFeedingPlan records the actual execution of a feeding plan. The plan
// may only be completed once (guarded atomically inside the transaction), the
// execution time may not be earlier than the plan date, and the reservation
// must still be active (not cancelled or checked_out). The reservation-status
// check is performed inside the same transaction so a concurrent check-out
// cannot let an execution slip through.
func (svc *Service) ExecuteFeedingPlan(id string, req ExecuteFeedingReq) (*FeedingPlan, error) {
	cur, err := svc.GetFeedingPlan(id)
	if err != nil {
		return nil, err
	}
	if cur.Status != PlanStatusPending {
		return nil, Conflict(fmt.Sprintf("feeding plan already in status '%s'", cur.Status))
	}
	if trimAll(req.ExecutedBy) == "" {
		return nil, ValidationError([]FieldError{{Field: "executed_by", Message: "executed_by is required"}})
	}
	// Execution time defaults to now. Both the default and a supplied timestamp
	// must not be earlier than the plan date.
	completedAt := nowTS()
	if c := trimAll(req.CompletedAt); c != "" {
		if _, perr := time.Parse(time.RFC3339, c); perr != nil {
			return nil, ValidationError([]FieldError{{Field: "completed_at", Message: "completed_at must be RFC3339, e.g. 2026-08-16T08:00:00Z"}})
		}
		completedAt = c
	}
	ct, _ := time.Parse(time.RFC3339, completedAt)
	planDay, derr := parseDate(cur.ExecutionDate)
	if derr != nil {
		return nil, BadRequest("plan has an invalid execution_date: " + cur.ExecutionDate)
	}
	if ct.Before(planDay) {
		return nil, Conflict("execution time must not be earlier than the plan date")
	}
	return svc.feedingTransition(id, PlanStatusPending, PlanStatusCompleted, "execute",
		"executed_by="+trimAll(req.ExecutedBy), trimAll(req.Operator), func(tx *sql.Tx) error {
			// Reservation must still be active: cancelled or checked-out
			// reservations cannot receive new execution records.
			var resvStatus string
			err := tx.QueryRow(`SELECT status FROM reservations WHERE id=? AND deleted_at IS NULL`, cur.ReservationID).Scan(&resvStatus)
			if err == sql.ErrNoRows {
				return NotFound("reservation", cur.ReservationID)
			}
			if err != nil {
				return Errf("lookup reservation: %v", err)
			}
			if resvStatus != StatusConfirmed && resvStatus != StatusCheckedIn {
				return Conflict(fmt.Sprintf("cannot execute plan for a reservation in status '%s'", resvStatus))
			}
			// Atomic complete-once guard: the UPDATE only matches a pending plan.
			res, err := tx.Exec(`UPDATE feeding_plans SET status=?,completed_at=?,executed_by=?,remarks=?,updated_at=? WHERE id=? AND status=? AND deleted_at IS NULL`,
				PlanStatusCompleted, completedAt, trimAll(req.ExecutedBy), trimAll(req.Remarks), nowTS(), id, PlanStatusPending)
			if err != nil {
				return Errf("execute feeding plan: %v", err)
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return Conflict("feeding plan was already completed or cancelled")
			}
			return nil
		})
}

// feedingTransition is the shared transactional chokepoint for status changes.
// It re-reads the plan to confirm the expected current status, opens a
// transaction, runs fn (which performs the guarded UPDATE), writes an audit
// row and commits. The expected→target status pair prevents illegal jumps.
func (svc *Service) feedingTransition(id, expected, target, action, details, operator string, fn func(*sql.Tx) error) (*FeedingPlan, error) {
	cur, err := svc.GetFeedingPlan(id)
	if err != nil {
		return nil, err
	}
	if cur.Status != expected {
		return nil, Conflict(fmt.Sprintf("cannot %s a feeding plan in status '%s'", action, cur.Status))
	}
	tx, err := svc.db.Begin()
	if err != nil {
		return nil, Errf("begin tx: %v", err)
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return nil, err
	}
	if err := audit(tx, "feeding_plan", id, action, details, operator); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, Errf("commit: %v", err)
	}
	return svc.GetFeedingPlan(id)
}

// FeedingSummary reports today's pending, today's completed and overdue plan
// counts. Today pending and overdue only count plans whose execution_date falls
// within the owning reservation's stay, so out-of-interval (invalid) plans never
// inflate the figures. Today completed is driven by the actual completion time
// (completed_at), so a plan scheduled for a past day but executed today still
// counts toward today's completed work.
func (svc *Service) FeedingSummary() (*FeedingSummary, error) {
	day := today()
	s := &FeedingSummary{Date: day}
	count := func(q string, args ...any) (int64, error) {
		var n int64
		if err := svc.db.QueryRow(q, args...).Scan(&n); err != nil {
			return 0, Errf("feeding summary: %v", err)
		}
		return n, nil
	}
	var err error
	if s.TodayPending, err = count(`SELECT COUNT(*) FROM feeding_plans fp JOIN reservations r ON r.id=fp.reservation_id WHERE fp.deleted_at IS NULL AND fp.status=? AND fp.execution_date=? AND fp.execution_date >= r.check_in_date AND fp.execution_date <= r.check_out_date`, PlanStatusPending, day); err != nil {
		return nil, err
	}
	if s.TodayCompleted, err = count(`SELECT COUNT(*) FROM feeding_plans WHERE deleted_at IS NULL AND status=? AND date(completed_at)=?`, PlanStatusCompleted, day); err != nil {
		return nil, err
	}
	if s.Overdue, err = count(`SELECT COUNT(*) FROM feeding_plans fp JOIN reservations r ON r.id=fp.reservation_id WHERE fp.deleted_at IS NULL AND fp.status=? AND fp.execution_date < ? AND fp.execution_date >= r.check_in_date AND fp.execution_date <= r.check_out_date`, PlanStatusPending, day); err != nil {
		return nil, err
	}
	return s, nil
}

// ----- validation & helpers -----

func validateFeedingPlan(req FeedingPlanReq, _ string) error {
	var fe []FieldError
	d := trimAll(req.ExecutionDate)
	if d == "" {
		fe = append(fe, FieldError{"execution_date", "execution_date is required"})
	} else if !validDate(d) {
		fe = append(fe, FieldError{"execution_date", "execution_date must be YYYY-MM-DD"})
	}
	if trimAll(req.TimeSlot) == "" {
		fe = append(fe, FieldError{"time_slot", "time_slot is required"})
	}
	if trimAll(req.FoodName) == "" {
		fe = append(fe, FieldError{"food_name", "food_name is required"})
	}
	if trimAll(req.Amount) == "" {
		fe = append(fe, FieldError{"amount", "amount is required"})
	}
	if trimAll(req.Assignee) == "" {
		fe = append(fe, FieldError{"assignee", "assignee is required"})
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	return nil
}

// buildFeedingWhere assembles the WHERE clause + args for a feeding plan query,
// honouring the optional overdue filter.
func buildFeedingWhere(f FeedingPlanFilter, alias string) ([]string, []any) {
	where, args := []string{alias + ".deleted_at IS NULL"}, []any{}
	if f.ReservationID != "" {
		where = append(where, alias+".reservation_id=?")
		args = append(args, f.ReservationID)
	}
	if f.Status != "" {
		where = append(where, alias+".status=?")
		args = append(args, f.Status)
	}
	if f.ExecutionDate != "" {
		where = append(where, alias+".execution_date=?")
		args = append(args, f.ExecutionDate)
	}
	if f.Assignee != "" {
		where = append(where, alias+".assignee=?")
		args = append(args, f.Assignee)
	}
	if f.Overdue {
		where = append(where, alias+".status=?", alias+".execution_date < ?")
		args = append(args, PlanStatusPending, today())
	}
	return where, args
}

func (svc *Service) scanFeedingPlan(r scanner) (*FeedingPlan, error) {
	fp := &FeedingPlan{}
	var amount, notes, assignee, completedAt, executedBy, remarks, del, petName, custName sql.NullString
	err := r.Scan(&fp.ID, &fp.ReservationID, &fp.ExecutionDate, &fp.TimeSlot, &fp.FoodName,
		&amount, &notes, &assignee, &fp.Status, &completedAt, &executedBy, &remarks,
		&fp.CreatedAt, &fp.UpdatedAt, &del, &petName, &custName)
	fp.Amount = ns(amount)
	fp.Notes = ns(notes)
	fp.Assignee = ns(assignee)
	fp.CompletedAt = ns(completedAt)
	fp.ExecutedBy = ns(executedBy)
	fp.Remarks = ns(remarks)
	fp.DeletedAt = ns(del)
	fp.PetName = ns(petName)
	fp.CustomerName = ns(custName)
	return fp, err
}

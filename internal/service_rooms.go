package internal

import (
	"database/sql"
	"strings"
)

// Room types

func (svc *Service) CreateRoomType(req RoomTypeReq) (*RoomType, error) {
	if err := validateRoomType(req); err != nil {
		return nil, err
	}
	now := nowTS()
	rt := &RoomType{
		ID: newID(), Name: trimAll(req.Name), Description: trimAll(req.Description),
		DailyRate: req.DailyRate, Capacity: req.Capacity, Status: normStatus(req.Status),
		CreatedAt: now, UpdatedAt: now,
	}
	_, err := svc.db.Exec(`INSERT INTO room_types(id,name,description,daily_rate,capacity,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		rt.ID, rt.Name, rt.Description, rt.DailyRate, rt.Capacity, rt.Status, rt.CreatedAt, rt.UpdatedAt)
	if err != nil {
		return nil, Errf("create room type: %v", err)
	}
	return rt, nil
}

func (svc *Service) GetRoomType(id string) (*RoomType, error) {
	rt, err := svc.scanRoomType(svc.db.QueryRow(
		`SELECT id,name,description,daily_rate,capacity,status,created_at,updated_at,deleted_at FROM room_types WHERE id=? AND deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("room_type", id)
	}
	if err != nil {
		return nil, Errf("get room type: %v", err)
	}
	return rt, nil
}

type RoomTypeFilter struct {
	Status string
	Page   int
	Size   int
}

func (svc *Service) ListRoomTypes(f RoomTypeFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	where, args := []string{"deleted_at IS NULL"}, []any{}
	if f.Status != "" {
		where = append(where, "status=?")
		args = append(args, f.Status)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM room_types WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count room types: %v", err)
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(
		`SELECT id,name,description,daily_rate,capacity,status,created_at,updated_at,deleted_at FROM room_types WHERE `+w+
			` ORDER BY created_at ASC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, Errf("list room types: %v", err)
	}
	defer rows.Close()
	items := []*RoomType{}
	for rows.Next() {
		rt, err := svc.scanRoomType(rows)
		if err != nil {
			return nil, Errf("scan room type: %v", err)
		}
		items = append(items, rt)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

func (svc *Service) UpdateRoomType(id string, req RoomTypeReq) (*RoomType, error) {
	if _, err := svc.GetRoomType(id); err != nil {
		return nil, err
	}
	if err := validateRoomType(req); err != nil {
		return nil, err
	}
	_, err := svc.db.Exec(`UPDATE room_types SET name=?,description=?,daily_rate=?,capacity=?,status=?,updated_at=? WHERE id=?`,
		trimAll(req.Name), trimAll(req.Description), req.DailyRate, req.Capacity, normStatus(req.Status), nowTS(), id)
	if err != nil {
		return nil, Errf("update room type: %v", err)
	}
	return svc.GetRoomType(id)
}

func (svc *Service) ArchiveRoomType(id string) error {
	res, err := svc.db.Exec(`UPDATE room_types SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, nowTS(), nowTS(), id)
	if err != nil {
		return Errf("archive room type: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("room_type", id)
	}
	return nil
}

func validateRoomType(req RoomTypeReq) error {
	var fe []FieldError
	if trimAll(req.Name) == "" {
		fe = append(fe, FieldError{"name", "name is required"})
	}
	if req.DailyRate < 0 {
		fe = append(fe, FieldError{"daily_rate", "daily_rate must be >= 0"})
	}
	if req.Capacity < 0 {
		fe = append(fe, FieldError{"capacity", "capacity must be >= 0"})
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	return nil
}

func (svc *Service) scanRoomType(r scanner) (*RoomType, error) {
	rt := &RoomType{}
	var del sql.NullString
	var desc sql.NullString
	err := r.Scan(&rt.ID, &rt.Name, &desc, &rt.DailyRate, &rt.Capacity, &rt.Status, &rt.CreatedAt, &rt.UpdatedAt, &del)
	rt.Description = ns(desc)
	rt.DeletedAt = ns(del)
	return rt, err
}

// Rooms (房位)

func (svc *Service) CreateRoom(req RoomReq) (*Room, error) {
	if err := validateRoom(req, svc); err != nil {
		return nil, err
	}
	now := nowTS()
	rm := &Room{
		ID: newID(), RoomTypeID: trimAll(req.RoomTypeID), Name: trimAll(req.Name),
		Status: roomStatus(req.Status), CreatedAt: now, UpdatedAt: now,
	}
	_, err := svc.db.Exec(`INSERT INTO rooms(id,room_type_id,name,status,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
		rm.ID, rm.RoomTypeID, rm.Name, rm.Status, rm.CreatedAt, rm.UpdatedAt)
	if err != nil {
		return nil, Errf("create room: %v", err)
	}
	return rm, nil
}

func (svc *Service) GetRoom(id string) (*Room, error) {
	rm, err := svc.scanRoom(svc.db.QueryRow(
		`SELECT id,room_type_id,name,status,created_at,updated_at,deleted_at FROM rooms WHERE id=? AND deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return nil, NotFound("room", id)
	}
	if err != nil {
		return nil, Errf("get room: %v", err)
	}
	return rm, nil
}

type RoomFilter struct {
	RoomTypeID string
	Status     string
	Page       int
	Size       int
}

func (svc *Service) ListRooms(f RoomFilter) (*Page, error) {
	page, size := clampPage(f.Page, f.Size)
	where, args := []string{"r.deleted_at IS NULL"}, []any{}
	if f.RoomTypeID != "" {
		where = append(where, "r.room_type_id=?")
		args = append(args, f.RoomTypeID)
	}
	if f.Status != "" {
		where = append(where, "r.status=?")
		args = append(args, f.Status)
	}
	w := strings.Join(where, " AND ")
	var total int64
	if err := svc.db.QueryRow("SELECT COUNT(*) FROM rooms r WHERE "+w, args...).Scan(&total); err != nil {
		return nil, Errf("count rooms: %v", err)
	}
	queryArgs := append(args, size, offset(page, size))
	rows, err := svc.db.Query(
		`SELECT r.id,r.room_type_id,r.name,r.status,r.created_at,r.updated_at,r.deleted_at FROM rooms r WHERE `+w+
			` ORDER BY r.created_at ASC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, Errf("list rooms: %v", err)
	}
	defer rows.Close()
	items := []*Room{}
	for rows.Next() {
		rm, err := svc.scanRoom(rows)
		if err != nil {
			return nil, Errf("scan room: %v", err)
		}
		items = append(items, rm)
	}
	return &Page{Items: items, Total: total, Page: page, Size: size}, nil
}

func (svc *Service) UpdateRoom(id string, req RoomReq) (*Room, error) {
	if _, err := svc.GetRoom(id); err != nil {
		return nil, err
	}
	if err := validateRoom(req, svc); err != nil {
		return nil, err
	}
	_, err := svc.db.Exec(`UPDATE rooms SET room_type_id=?,name=?,status=?,updated_at=? WHERE id=?`,
		trimAll(req.RoomTypeID), trimAll(req.Name), roomStatus(req.Status), nowTS(), id)
	if err != nil {
		return nil, Errf("update room: %v", err)
	}
	return svc.GetRoom(id)
}

func (svc *Service) ArchiveRoom(id string) error {
	res, err := svc.db.Exec(`UPDATE rooms SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL`, nowTS(), nowTS(), id)
	if err != nil {
		return Errf("archive room: %v", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return NotFound("room", id)
	}
	return nil
}

func validateRoom(req RoomReq, svc *Service) error {
	var fe []FieldError
	if trimAll(req.RoomTypeID) == "" {
		fe = append(fe, FieldError{"room_type_id", "room_type_id is required"})
	}
	if trimAll(req.Name) == "" {
		fe = append(fe, FieldError{"name", "room name is required"})
	}
	if len(fe) > 0 {
		return ValidationError(fe)
	}
	var del sql.NullString
	err := svc.db.QueryRow(`SELECT deleted_at FROM room_types WHERE id=?`, trimAll(req.RoomTypeID)).Scan(&del)
	if err == sql.ErrNoRows {
		return BadRequest("room type does not exist: " + trimAll(req.RoomTypeID))
	}
	if err != nil {
		return Errf("lookup room type: %v", err)
	}
	if del.Valid {
		return Conflict("room type is archived: " + trimAll(req.RoomTypeID))
	}
	return nil
}

func (svc *Service) scanRoom(r scanner) (*Room, error) {
	rm := &Room{}
	var del sql.NullString
	err := r.Scan(&rm.ID, &rm.RoomTypeID, &rm.Name, &rm.Status, &rm.CreatedAt, &rm.UpdatedAt, &del)
	rm.DeletedAt = ns(del)
	return rm, err
}

// roomStatus normalises a room status, defaulting to "available".
func roomStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "occupied":
		return "occupied"
	case "maintenance":
		return "maintenance"
	default:
		return "available"
	}
}

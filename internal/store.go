package internal

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// nowTS returns the current UTC timestamp in RFC3339 form.
func nowTS() string { return time.Now().UTC().Format(time.RFC3339) }

// today returns today's date in UTC (YYYY-MM-DD).
func today() string { return time.Now().UTC().Format("2006-01-02") }

// dateDays returns the date n days relative to today (n may be negative).
func dateDays(n int) string {
	return time.Now().UTC().AddDate(0, 0, n).Format("2006-01-02")
}

// Store wraps the SQLite database connection and offers data-access methods.
type Store struct {
	db *sql.DB
}

// Open opens (or creates) the SQLite database at path, applies migrations and
// seeds sample data on first start. It enables WAL mode, foreign keys and a
// generous busy timeout so concurrent writers cooperate.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite serialises writes through a single connection; a small pool keeps
	// reads responsive while avoiding "database is locked" under contention.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := s.seed(); err != nil {
		return nil, fmt.Errorf("seed: %w", err)
	}
	return s, nil
}

// Close releases the database connection.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the underlying connection for transactional service methods.
func (s *Store) DB() *sql.DB { return s.db }

const schema = `
CREATE TABLE IF NOT EXISTS customers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  phone TEXT NOT NULL,
  email TEXT NOT NULL DEFAULT '',
  address TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE TABLE IF NOT EXISTS pets (
  id TEXT PRIMARY KEY,
  customer_id TEXT NOT NULL REFERENCES customers(id),
  name TEXT NOT NULL,
  species TEXT NOT NULL DEFAULT '',
  breed TEXT NOT NULL,
  gender TEXT NOT NULL DEFAULT '',
  birth_date TEXT NOT NULL DEFAULT '',
  weight REAL NOT NULL DEFAULT 0,
  health_notes TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE TABLE IF NOT EXISTS room_types (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  daily_rate REAL NOT NULL DEFAULT 0,
  capacity INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'active',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE TABLE IF NOT EXISTS rooms (
  id TEXT PRIMARY KEY,
  room_type_id TEXT NOT NULL REFERENCES room_types(id),
  name TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'available',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE TABLE IF NOT EXISTS reservations (
  id TEXT PRIMARY KEY,
  customer_id TEXT NOT NULL REFERENCES customers(id),
  pet_id TEXT NOT NULL REFERENCES pets(id),
  room_type_id TEXT NOT NULL REFERENCES room_types(id),
  room_id TEXT REFERENCES rooms(id),
  check_in_date TEXT NOT NULL,
  check_out_date TEXT NOT NULL,
  actual_check_in_at TEXT NOT NULL DEFAULT '',
  actual_check_out_at TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  cancel_reason TEXT NOT NULL DEFAULT '',
  health_notes TEXT NOT NULL DEFAULT '',
  handler TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  operator TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE TABLE IF NOT EXISTS care_records (
  id TEXT PRIMARY KEY,
  reservation_id TEXT NOT NULL REFERENCES reservations(id),
  pet_id TEXT NOT NULL REFERENCES pets(id),
  type TEXT NOT NULL,
  content TEXT NOT NULL DEFAULT '',
  recorded_by TEXT NOT NULL,
  recorded_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE TABLE IF NOT EXISTS audit_logs (
  id TEXT PRIMARY KEY,
  entity_type TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  action TEXT NOT NULL,
  details TEXT NOT NULL DEFAULT '',
  operator TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS health_credentials (
  id TEXT PRIMARY KEY,
  pet_id TEXT NOT NULL REFERENCES pets(id),
  type TEXT NOT NULL,
  number TEXT NOT NULL,
  issuer TEXT NOT NULL DEFAULT '',
  attachment_url TEXT NOT NULL DEFAULT '',
  issued_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'active',
  note TEXT NOT NULL DEFAULT '',
  operator TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_health_credentials_number ON health_credentials(number);
CREATE INDEX IF NOT EXISTS idx_health_pet ON health_credentials(pet_id, type, status);
CREATE INDEX IF NOT EXISTS idx_reservations_pet ON reservations(pet_id, status);
CREATE INDEX IF NOT EXISTS idx_reservations_room ON reservations(room_id, status);
CREATE INDEX IF NOT EXISTS idx_reservations_dates ON reservations(check_in_date, check_out_date);
CREATE INDEX IF NOT EXISTS idx_care_res ON care_records(reservation_id);
CREATE INDEX IF NOT EXISTS idx_audit_entity ON audit_logs(entity_type, entity_id);
`

func (s *Store) migrate() error {
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// CREATE TABLE IF NOT EXISTS only adds columns to brand-new databases; an
	// existing health_credentials table keeps its original column set. Backfill
	// any missing columns with an idempotent ALTER so older databases are brought
	// up to the current schema on startup.
	for _, c := range []struct{ name, def string }{
		{"issuer", "TEXT NOT NULL DEFAULT ''"},
		{"attachment_url", "TEXT NOT NULL DEFAULT ''"},
	} {
		exists, err := s.columnExists("health_credentials", c.name)
		if err != nil {
			return fmt.Errorf("check column %s: %w", c.name, err)
		}
		if !exists {
			if _, err := s.db.Exec(fmt.Sprintf("ALTER TABLE health_credentials ADD COLUMN %s %s", c.name, c.def)); err != nil {
				return fmt.Errorf("add column %s: %w", c.name, err)
			}
		}
	}
	// Credential numbers remain reserved even after soft deletion. Recreate the
	// index so databases created by an earlier migration do not retain a partial
	// uniqueness rule that excluded archived rows.
	if _, err := s.db.Exec(`DROP INDEX IF EXISTS uq_health_credentials_number;
CREATE UNIQUE INDEX uq_health_credentials_number ON health_credentials(number);`); err != nil {
		return fmt.Errorf("enforce health credential number uniqueness: %w", err)
	}
	return nil
}

// columnExists reports whether the named table has a column with the given name.
// Used to make ALTER TABLE migrations idempotent across existing databases.
func (s *Store) columnExists(table, column string) (bool, error) {
	rows, err := s.db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// seed inserts a few sample room types (and rooms) the first time the
// database is created, so the service is usable immediately.
func (s *Store) seed() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM room_types`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	samples := []RoomType{
		{Name: "标准猫房", Description: "适合单只猫，含猫砂盆与爬架", DailyRate: 80, Capacity: 8},
		{Name: "豪华猫套房", Description: "独立空间，多层级活动区", DailyRate: 150, Capacity: 4},
		{Name: "标准犬房", Description: "适合中小型犬，每日遛狗两次", DailyRate: 100, Capacity: 10},
		{Name: "大型犬房", Description: "适合大型犬，带户外活动区", DailyRate: 180, Capacity: 6},
	}
	now := nowTS()
	for _, rt := range samples {
		id := newID()
		if _, err := s.db.Exec(`INSERT INTO room_types(id,name,description,daily_rate,capacity,status,created_at,updated_at) VALUES(?,?,?,?,?, 'active', ?, ?)`,
			id, rt.Name, rt.Description, rt.DailyRate, rt.Capacity, now, now); err != nil {
			return err
		}
		// create one sample room per room type so check-in can be tested
		rid := newID()
		if _, err := s.db.Exec(`INSERT INTO rooms(id,room_type_id,name,status,created_at,updated_at) VALUES(?, ?, ?, 'available', ?, ?)`,
			rid, id, rt.Name+"-01", now, now); err != nil {
			return err
		}
	}
	return nil
}

// ---------- audit ----------

// audit writes a single audit-log row using the given executor, which may be a
// *sql.Tx (so the audit participates in the caller's transaction) or *sql.DB.
func audit(tx dbExec, entity, id, action, details, operator string) error {
	_, err := tx.Exec(`INSERT INTO audit_logs(id,entity_type,entity_id,action,details,operator,created_at) VALUES(?,?,?,?,?,?,?)`,
		newID(), entity, id, action, details, operator, nowTS())
	return err
}

// dbExec is the common subset of *sql.DB and *sql.Tx used by helpers.
type dbExec interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

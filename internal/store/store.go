// Package store keeps musicboxd's state in SQLite (DESIGN.md §11):
// schedules, settings, and windows that ended early (so a reboot doesn't
// restart a show whose playlist already ran out).
//
// Schedules are stored as JSON documents in the API's own format, so the
// schema doesn't change every time a schedule field does.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"

	"forgejo.familybrown.org/dan/pi-musicbox/internal/scheduler"
)

// ErrNotFound is returned for a missing schedule.
var ErrNotFound = errors.New("not found")

// Store is the database.
type Store struct {
	db *sql.DB
}

// migrations[i] takes the schema from user_version i to i+1.
var migrations = []string{
	`CREATE TABLE schedules (
		id   INTEGER PRIMARY KEY,
		data TEXT NOT NULL
	);
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	CREATE TABLE finished_windows (
		key  TEXT PRIMARY KEY,
		stop INTEGER NOT NULL
	);`,
	// Battery history: one row per minute, 30 days (§9.3).
	`CREATE TABLE power_minutes (
		ts    INTEGER PRIMARY KEY, -- Unix seconds, start of the minute
		volts REAL NOT NULL,
		amps  REAL NOT NULL,       -- > 0 discharging
		soc   REAL,                -- 0–1, NULL while estimating
		temp  REAL                 -- °C, NULL without a sensor
	);`,
}

// Open opens (creating if needed) and migrates the database at path.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: SQLite serializes writes anyway, and this keeps the
	// pragmas and transactions simple on a 512 MB device.
	db.SetMaxOpenConns(1)
	s := &Store{db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this musicboxd (%d)", v, len(migrations))
	}
	for ; v < len(migrations); v++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Schedules returns all schedules, ordered by ID.
func (s *Store) Schedules(ctx context.Context) ([]scheduler.Schedule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, data FROM schedules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []scheduler.Schedule{}
	for rows.Next() {
		var id int64
		var data string
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		var sc scheduler.Schedule
		if err := json.Unmarshal([]byte(data), &sc); err != nil {
			return nil, fmt.Errorf("schedule %d: %w", id, err)
		}
		sc.ID = id
		out = append(out, sc)
	}
	return out, rows.Err()
}

// Schedule returns one schedule.
func (s *Store) Schedule(ctx context.Context, id int64) (scheduler.Schedule, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM schedules WHERE id = ?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return scheduler.Schedule{}, ErrNotFound
	}
	if err != nil {
		return scheduler.Schedule{}, err
	}
	var sc scheduler.Schedule
	err = json.Unmarshal([]byte(data), &sc)
	sc.ID = id
	return sc, err
}

// CreateSchedule validates and stores a new schedule, assigning its ID
// (any ID in sc is ignored).
func (s *Store) CreateSchedule(ctx context.Context, sc scheduler.Schedule) (scheduler.Schedule, error) {
	if err := sc.Validate(); err != nil {
		return sc, err
	}
	sc.ID = 0
	data, err := json.Marshal(sc)
	if err != nil {
		return sc, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO schedules (data) VALUES (?)`, string(data))
	if err != nil {
		return sc, err
	}
	sc.ID, err = res.LastInsertId()
	return sc, err
}

// UpdateSchedule validates and replaces the schedule with sc.ID.
func (s *Store) UpdateSchedule(ctx context.Context, sc scheduler.Schedule) error {
	if err := sc.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE schedules SET data = ? WHERE id = ?`, string(data), sc.ID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteSchedule removes a schedule.
func (s *Store) DeleteSchedule(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM schedules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

func mustAffect(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

const settingsKey = "scheduler"

// Settings returns the scheduler settings (zero value if never saved).
func (s *Store) Settings(ctx context.Context) (scheduler.Settings, error) {
	var v scheduler.Settings
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal([]byte(data), &v)
	return v, err
}

// SaveSettings validates and stores the scheduler settings.
func (s *Store) SaveSettings(ctx context.Context, v scheduler.Settings) error {
	if err := v.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		settingsKey, string(data))
	return err
}

// Config loads settings and schedules as a scheduler Config. A schedule
// that no longer validates (e.g. after an upgrade) is an error, not
// silently dropped.
func (s *Store) Config(ctx context.Context) (scheduler.Config, error) {
	set, err := s.Settings(ctx)
	if err != nil {
		return scheduler.Config{}, err
	}
	scs, err := s.Schedules(ctx)
	if err != nil {
		return scheduler.Config{}, err
	}
	return scheduler.BuildConfig(set, scs)
}

// Empty reports whether nothing has been configured yet.
func (s *Store) Empty(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM schedules) + (SELECT count(*) FROM settings WHERE key = ?)`, settingsKey).Scan(&n)
	return n == 0, err
}

// Import stores a schedule file's settings and schedules, keeping their
// IDs. Used once, to bring a Phase 1 JSON file into the database.
func (s *Store) Import(ctx context.Context, f scheduler.File) error {
	if _, err := scheduler.BuildConfig(f.Settings, f.Schedules); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	set, _ := json.Marshal(f.Settings)
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)`, settingsKey, string(set)); err != nil {
		return err
	}
	for _, sc := range f.Schedules {
		data, _ := json.Marshal(sc)
		if _, err := tx.ExecContext(ctx, `INSERT INTO schedules (id, data) VALUES (?, ?)`, sc.ID, string(data)); err != nil {
			return fmt.Errorf("schedule %d: %w", sc.ID, err)
		}
	}
	return tx.Commit()
}

// FinishedWindows returns windows that ended early, by Window.Key.
func (s *Store) FinishedWindows(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, stop FROM finished_windows`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var k string
		var stop int64
		if err := rows.Scan(&k, &stop); err != nil {
			return nil, err
		}
		out[k] = time.Unix(stop, 0)
	}
	return out, rows.Err()
}

// MarkFinished records a window that ended early, and prunes entries
// whose window stopped more than two days ago.
func (s *Store) MarkFinished(ctx context.Context, key string, stop time.Time) error {
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO finished_windows (key, stop) VALUES (?, ?)`, key, stop.Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM finished_windows WHERE stop < ?`, time.Now().Add(-48*time.Hour).Unix())
	return err
}

// GetJSON loads the setting key into v. ok is false if it isn't set.
func (s *Store) GetJSON(ctx context.Context, key string, v any) (ok bool, err error) {
	var data string
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(data), v)
}

// SetJSON stores v as the setting key.
func (s *Store) SetJSON(ctx context.Context, key string, v any) error {
	if key == settingsKey {
		return errors.New("use SaveSettings for scheduler settings")
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		key, string(data))
	return err
}

// PowerMinute is one minute of averaged battery readings.
type PowerMinute struct {
	At    time.Time `json:"t"`
	Volts float64   `json:"v"`
	Amps  float64   `json:"a"`
	SoC   *float64  `json:"soc,omitempty"`
	Temp  *float64  `json:"temp,omitempty"`
}

// historyDays is how long power history is kept.
const historyDays = 30

// AddPowerMinute stores one minute and prunes rows older than 30 days.
func (s *Store) AddPowerMinute(ctx context.Context, m PowerMinute) error {
	if _, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO power_minutes (ts, volts, amps, soc, temp) VALUES (?, ?, ?, ?, ?)`,
		m.At.Unix(), m.Volts, m.Amps, m.SoC, m.Temp); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM power_minutes WHERE ts < ?`,
		m.At.Add(-historyDays*24*time.Hour).Unix())
	return err
}

// PowerHistory returns the minutes in [from, to), oldest first.
func (s *Store) PowerHistory(ctx context.Context, from, to time.Time) ([]PowerMinute, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, volts, amps, soc, temp FROM power_minutes WHERE ts >= ? AND ts < ? ORDER BY ts`,
		from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PowerMinute{}
	for rows.Next() {
		var m PowerMinute
		var ts int64
		if err := rows.Scan(&ts, &m.Volts, &m.Amps, &m.SoC, &m.Temp); err != nil {
			return nil, err
		}
		m.At = time.Unix(ts, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}

package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

const sqliteSchema = `
CREATE TABLE IF NOT EXISTS rsvps (
	id          INTEGER PRIMARY KEY,
	guest_token TEXT    NOT NULL DEFAULT '',
	name        TEXT    NOT NULL,
	mobile      TEXT    NOT NULL UNIQUE,
	attending   INTEGER NOT NULL,
	guests      INTEGER NOT NULL,
	wish        TEXT    NOT NULL DEFAULT '',
	created_at  TEXT    NOT NULL,
	updated_at  TEXT    NOT NULL
);
CREATE TABLE IF NOT EXISTS quiz_answers (
	id          INTEGER PRIMARY KEY,
	guest_token TEXT NOT NULL,
	name        TEXT NOT NULL DEFAULT '',
	question    TEXT NOT NULL,
	answer      TEXT NOT NULL,
	created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS quiz_answers_guest ON quiz_answers (guest_token);
`

// postgresSchema matches sqliteSchema. Timestamps stay RFC 3339 text so both
// databases scan the same way.
const postgresSchema = `
CREATE TABLE IF NOT EXISTS rsvps (
	id          BIGINT  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	guest_token TEXT    NOT NULL DEFAULT '',
	name        TEXT    NOT NULL,
	mobile      TEXT    NOT NULL UNIQUE,
	attending   BOOLEAN NOT NULL,
	guests      INTEGER NOT NULL,
	wish        TEXT    NOT NULL DEFAULT '',
	created_at  TEXT    NOT NULL,
	updated_at  TEXT    NOT NULL
);
CREATE TABLE IF NOT EXISTS quiz_answers (
	id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	guest_token TEXT NOT NULL,
	name        TEXT NOT NULL DEFAULT '',
	question    TEXT NOT NULL,
	answer      TEXT NOT NULL,
	created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS quiz_answers_guest ON quiz_answers (guest_token);
`

// ist is used for display only; timestamps are stored in UTC.
var ist = time.FixedZone("IST", 5*3600+30*60)

// store keeps RSVPs and quiz answers in SQLite or Postgres. Queries are
// written with ? placeholders and rebound for Postgres.
type store struct {
	db       *sql.DB
	postgres bool
}

type rsvp struct {
	GuestToken string
	Name       string
	Mobile     string
	Attending  bool
	Guests     int
	Wish       string
	UpdatedAt  time.Time
}

type quizAnswer struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// quizRow is one stored answer, with the name the guest gave for the quiz and
// the names of any RSVPs sharing its guest token.
type quizRow struct {
	GuestToken string
	Name       string
	RSVPNames  string
	CreatedAt  time.Time
	quizAnswer
}

// columnsAdded lists columns added after the first release, so databases
// created by an earlier version get them on startup.
var columnsAdded = []struct{ table, column, def string }{
	{"quiz_answers", "name", "TEXT NOT NULL DEFAULT ''"},
}

func openSQLite(path string) (*store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrateSQLite(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

// openPostgres connects to a Postgres URL or keyword/value DSN, e.g. a Cloud
// SQL unix socket: "host=/cloudsql/PROJECT:REGION:INSTANCE user=… dbname=…".
func openPostgres(dsn string) (*store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	// Small pool: several Cloud Run instances share the server's connection limit.
	db.SetMaxOpenConns(4)
	db.SetConnMaxIdleTime(time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := migratePostgres(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &store{db: db, postgres: true}, nil
}

func migratePostgres(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Instances starting together would otherwise race on CREATE TABLE IF NOT EXISTS.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(20270120)`); err != nil {
		return fmt.Errorf("lock schema: %w", err)
	}
	if _, err := tx.ExecContext(ctx, postgresSchema); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	return tx.Commit()
}

func migrateSQLite(db *sql.DB) error {
	if _, err := db.Exec(sqliteSchema); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	for _, c := range columnsAdded {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.column).Scan(&n); err != nil {
			return fmt.Errorf("inspect %s: %w", c.table, err)
		}
		if n > 0 {
			continue
		}
		// Identifiers come from columnsAdded above, never from input.
		if _, err := db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, c.table, c.column, c.def)); err != nil {
			return fmt.Errorf("add %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

func (s *store) Close() error { return s.db.Close() }

// rebind rewrites ? placeholders as $1, $2, … for Postgres. The queries here
// have no ? inside string literals.
func (s *store) rebind(query string) string {
	if !s.postgres {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// upsertRSVP inserts an RSVP, or updates the existing one for the same mobile.
func (s *store) upsertRSVP(ctx context.Context, r rsvp) error {
	ts := now()
	_, err := s.db.ExecContext(ctx, s.rebind(`
		INSERT INTO rsvps (guest_token, name, mobile, attending, guests, wish, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (mobile) DO UPDATE SET
			guest_token = COALESCE(NULLIF(excluded.guest_token, ''), rsvps.guest_token),
			name        = excluded.name,
			attending   = excluded.attending,
			guests      = excluded.guests,
			wish        = excluded.wish,
			updated_at  = excluded.updated_at`),
		r.GuestToken, r.Name, r.Mobile, r.Attending, r.Guests, r.Wish, ts, ts)
	return err
}

// replaceQuiz stores a guest's answers, replacing any they submitted before.
func (s *store) replaceQuiz(ctx context.Context, token, name string, answers []quizAnswer) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM quiz_answers WHERE guest_token = ?`), token); err != nil {
		return err
	}
	ts := now()
	insert := s.rebind(`INSERT INTO quiz_answers (guest_token, name, question, answer, created_at) VALUES (?, ?, ?, ?, ?)`)
	for _, a := range answers {
		if _, err := tx.ExecContext(ctx, insert,
			token, name, a.Question, a.Answer, ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *store) listRSVPs(ctx context.Context) ([]rsvp, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT guest_token, name, mobile, attending, guests, wish, updated_at
		FROM rsvps ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []rsvp
	for rows.Next() {
		var r rsvp
		var updated string
		if err := rows.Scan(&r.GuestToken, &r.Name, &r.Mobile, &r.Attending, &r.Guests, &r.Wish, &updated); err != nil {
			return nil, err
		}
		if r.UpdatedAt, err = time.Parse(time.RFC3339, updated); err != nil {
			return nil, fmt.Errorf("parse updated_at %q: %w", updated, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// listQuiz returns all answers in submission order. RSVPNames is empty for
// guests who took the quiz but never RSVPed from the same browser.
func (s *store) listQuiz(ctx context.Context) ([]quizRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT q.guest_token, q.name, COALESCE(r.names, ''), q.question, q.answer, q.created_at
		FROM quiz_answers q
		LEFT JOIN (
			SELECT guest_token, string_agg(name, ', ') AS names
			FROM rsvps WHERE guest_token <> '' GROUP BY guest_token
		) r ON r.guest_token = q.guest_token
		ORDER BY q.created_at, q.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []quizRow
	for rows.Next() {
		var q quizRow
		var created string
		if err := rows.Scan(&q.GuestToken, &q.Name, &q.RSVPNames, &q.Question, &q.Answer, &created); err != nil {
			return nil, err
		}
		if q.CreatedAt, err = time.Parse(time.RFC3339, created); err != nil {
			return nil, fmt.Errorf("parse created_at %q: %w", created, err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

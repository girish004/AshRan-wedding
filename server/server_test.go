package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPassword = "s3cret"

func newTestServer(t *testing.T) (http.Handler, *store) {
	t.Helper()
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	for name, body := range map[string]string{
		"index.html":     "<h1>invite</h1>",
		"assets/a.txt":   "asset",
		"server/main.go": "package main",
		"data/secret.db": "secret",
		"README.txt":     "readme",
	} {
		p := filepath.Join(site, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	st := openTestStore(t, filepath.Join(dir, "test.db"))
	return newMux(st, os.DirFS(site), testPassword), st
}

// openTestStore opens the Postgres at TEST_DATABASE_URL, emptied first, when
// it is set, and a SQLite file at sqlitePath otherwise.
func openTestStore(t *testing.T, sqlitePath string) *store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	var st *store
	var err error
	if url != "" {
		st, err = openPostgres(url)
	} else {
		st, err = openSQLite(sqlitePath)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if url != "" {
		if _, err := st.db.Exec(`TRUNCATE rsvps, quiz_answers`); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func post(t *testing.T, h http.Handler, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	var out map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s response: %v", path, err)
	}
	return rec.Code, out
}

func get(t *testing.T, h http.Handler, path, password string) (int, string, http.Header) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if password != "" {
		req.SetBasicAuth(adminUser, password)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String(), rec.Header()
}

func TestRSVPValidation(t *testing.T) {
	srv, _ := newTestServer(t)
	long := strings.Repeat("a", maxWishLen+1)
	tests := []struct {
		name, body string
		want       int
		wantErr    string
	}{
		{"valid", `{"name":"Priya","mobile":"+91 98765-43210","attending":true,"guests":2}`, 201, ""},
		{"declined, guests ignored", `{"name":"Kumar","mobile":"9876500000","attending":false,"guests":0}`, 201, ""},
		{"missing name", `{"name":"  ","mobile":"9876543210","attending":true,"guests":1}`, 400, "name"},
		{"short mobile", `{"name":"A","mobile":"12345","attending":true,"guests":1}`, 400, "mobile"},
		{"letters in mobile", `{"name":"A","mobile":"98765abcde","attending":true,"guests":1}`, 400, "mobile"},
		{"attending missing", `{"name":"A","mobile":"9876543210","guests":1}`, 400, "attend"},
		{"zero guests", `{"name":"A","mobile":"9876543210","attending":true,"guests":0}`, 400, "guests"},
		{"too many guests", `{"name":"A","mobile":"9876543210","attending":true,"guests":11}`, 400, "guests"},
		{"wish too long", `{"name":"A","mobile":"9876543210","attending":false,"wish":"` + long + `"}`, 400, "wish"},
		{"unknown field", `{"name":"A","mobile":"9876543210","attending":false,"admin":true}`, 400, "Invalid request"},
		{"not json", `hello`, 400, "Invalid request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out := post(t, srv, "/api/rsvp", tt.body)
			if code != tt.want {
				t.Fatalf("status = %d, want %d (body %v)", code, tt.want, out)
			}
			if tt.wantErr != "" {
				if msg, _ := out["error"].(string); !strings.Contains(msg, tt.wantErr) {
					t.Errorf("error = %q, want it to mention %q", msg, tt.wantErr)
				}
			}
		})
	}
}

func TestRSVPUpsertsOnMobile(t *testing.T) {
	srv, st := newTestServer(t)
	if code, out := post(t, srv, "/api/rsvp", `{"guest_token":"g1","name":"Priya","mobile":"98765 43210","attending":true,"guests":2}`); code != 201 {
		t.Fatalf("first rsvp: %d %v", code, out)
	}
	if code, out := post(t, srv, "/api/rsvp", `{"name":"Priya K","mobile":"9876543210","attending":false,"guests":3,"wish":"Congrats!"}`); code != 201 {
		t.Fatalf("second rsvp: %d %v", code, out)
	}

	got, err := st.listRSVPs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d rsvps, want 1: %+v", len(got), got)
	}
	r := got[0]
	if r.Name != "Priya K" || r.Attending || r.Guests != 0 || r.Wish != "Congrats!" || r.GuestToken != "g1" {
		t.Errorf("unexpected row after upsert: %+v", r)
	}
}

func TestQuiz(t *testing.T) {
	srv, st := newTestServer(t)

	bad := []string{
		`{"name":"A","answers":[{"question":"q","answer":"Both"}]}`,
		`{"guest_token":"g1","answers":[{"question":"q","answer":"Both"}]}`,
		`{"guest_token":"g1","name":"   ","answers":[{"question":"q","answer":"Both"}]}`,
		`{"guest_token":"g1","name":"A","answers":[]}`,
		`{"guest_token":"g1","name":"A","answers":[{"question":"q","answer":"Neither"}]}`,
		`{"guest_token":"g1","name":"A","answers":[{"question":"","answer":"Both"}]}`,
	}
	for _, body := range bad {
		if code, _ := post(t, srv, "/api/quiz", body); code != 400 {
			t.Errorf("POST %s: status %d, want 400", body, code)
		}
	}

	if code, out := post(t, srv, "/api/quiz", `{"guest_token":"g1","name":"Priya","answers":[{"question":"q1","answer":"Ashwatha"},{"question":"q2","answer":"Ranjith"}]}`); code != 201 {
		t.Fatalf("quiz: %d %v", code, out)
	}
	// Retaking the quiz replaces the earlier answers.
	if code, out := post(t, srv, "/api/quiz", `{"guest_token":"g1","name":" Priya K ","answers":[{"question":"q1","answer":"Both"}]}`); code != 201 {
		t.Fatalf("quiz retake: %d %v", code, out)
	}
	rows, err := st.listQuiz(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Answer != "Both" || rows[0].Name != "Priya K" {
		t.Errorf("rows after retake = %+v, want single Both by Priya K", rows)
	}
}

// A database created before the quiz asked for a name gets the column added,
// and its old answers show up as the RSVP name or "Anonymous".
func TestMigratesOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`
		CREATE TABLE quiz_answers (id INTEGER PRIMARY KEY, guest_token TEXT NOT NULL,
			question TEXT NOT NULL, answer TEXT NOT NULL, created_at TEXT NOT NULL);
		INSERT INTO quiz_answers (guest_token, question, answer, created_at)
			VALUES ('old', 'q1', 'Both', '2026-12-01T10:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 { // the second open must find the column already there
		st, err := openSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
	}
	st, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	if err := st.replaceQuiz(ctx, "new", "Kumar", []quizAnswer{{"q1", "Ranjith"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.listQuiz(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, picks := summarizeQuiz(rows)
	if len(picks) != 2 || picks[0].Name != "Anonymous" || picks[1].Name != "Kumar" {
		t.Errorf("picks = %+v, want Anonymous then Kumar", picks)
	}
}

func TestAdmin(t *testing.T) {
	srv, _ := newTestServer(t)
	post(t, srv, "/api/rsvp", `{"guest_token":"g1","name":"<script>x</script>","mobile":"+919876543210","attending":true,"guests":2,"wish":"=HYPERLINK(\"evil\")"}`)
	post(t, srv, "/api/quiz", `{"guest_token":"g1","name":"Priya","answers":[{"question":"plan the next trip?","answer":"Ranjith"}]}`)
	post(t, srv, "/api/quiz", `{"guest_token":"g2","name":"Kumar","answers":[{"question":"plan the next trip?","answer":"Ranjith"},{"question":"=cook?","answer":"Both"}]}`)

	for _, path := range []string{"/admin", "/admin/rsvps.csv", "/admin/quiz.csv"} {
		if code, _, _ := get(t, srv, path, ""); code != 401 {
			t.Errorf("%s without auth: %d, want 401", path, code)
		}
		if code, _, _ := get(t, srv, path, "wrong"); code != 401 {
			t.Errorf("%s with wrong password: %d, want 401", path, code)
		}
	}

	code, body, _ := get(t, srv, "/admin", testPassword)
	if code != 200 {
		t.Fatalf("/admin: %d", code)
	}
	if strings.Contains(body, "<script>x") || !strings.Contains(body, "&lt;script&gt;x") {
		t.Error("guest name not HTML-escaped on admin page")
	}
	// html/template renders "+" as "&#43;".
	for _, want := range []string{"&#43;919876543210", "plan the next trip?", "<td>Priya</td>", "<td>Kumar</td>"} {
		if !strings.Contains(body, want) {
			t.Errorf("/admin missing %q", want)
		}
	}
	// Two Ranjith votes for the one question.
	if !strings.Contains(body, `<td class="num">0</td><td class="num">2</td>`) {
		t.Error("/admin tally does not show 2 votes for Ranjith")
	}

	code, csvBody, hdr := get(t, srv, "/admin/rsvps.csv", testPassword)
	if code != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/csv") {
		t.Fatalf("/admin/rsvps.csv: %d %s", code, hdr.Get("Content-Type"))
	}
	for _, want := range []string{"Name,Mobile,Attending", "'+919876543210", `"'=HYPERLINK(""evil"")"`, ",Yes,2,"} {
		if !strings.Contains(csvBody, want) {
			t.Errorf("csv missing %q:\n%s", want, csvBody)
		}
	}

	code, quizCSV, hdr := get(t, srv, "/admin/quiz.csv", testPassword)
	if code != 200 || !strings.Contains(hdr.Get("Content-Disposition"), "quiz.csv") {
		t.Fatalf("/admin/quiz.csv: %d %s", code, hdr.Get("Content-Disposition"))
	}
	lines := strings.Split(strings.TrimSpace(quizCSV), "\n")
	if len(lines) != 3 {
		t.Fatalf("quiz csv has %d lines, want header + 2:\n%s", len(lines), quizCSV)
	}
	if want := "Name,RSVP name,Finished (IST),plan the next trip?,'=cook?"; lines[0] != want {
		t.Errorf("quiz csv header = %q, want %q", lines[0], want)
	}
	// Priya has no "=cook?" answer; her RSVP name is linked by guest token.
	if !strings.HasPrefix(lines[1], "Priya,<script>x</script>,") || !strings.HasSuffix(lines[1], ",Ranjith,") {
		t.Errorf("quiz csv Priya row = %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "Kumar,,") || !strings.HasSuffix(lines[2], ",Ranjith,Both") {
		t.Errorf("quiz csv Kumar row = %q", lines[2])
	}
}

func TestStaticServing(t *testing.T) {
	srv, _ := newTestServer(t)
	tests := []struct {
		path string
		want int
	}{
		{"/", 200},
		{"/assets/a.txt", 200},
		{"/assets/", 404},
		{"/server/main.go", 404},
		{"/data/secret.db", 404},
		{"/README.txt", 404},
		{"/assets/../server/main.go", 307}, // mux redirects to the cleaned path, which is a 404 (above)
		{"/index.html", 404},               // only "/" serves the page
	}
	for _, tt := range tests {
		if code, _, _ := get(t, srv, tt.path, ""); code != tt.want {
			t.Errorf("GET %s = %d, want %d", tt.path, code, tt.want)
		}
	}
}

// The binary carries the real page, so it serves without any files on disk.
func TestEmbeddedSite(t *testing.T) {
	pages, err := siteFS("")
	if err != nil {
		t.Fatal(err)
	}
	srv := newMux(openTestStore(t, filepath.Join(t.TempDir(), "test.db")), pages, testPassword)
	if code, body, _ := get(t, srv, "/", ""); code != 200 || !strings.Contains(body, "Ashwatha") {
		t.Errorf("GET / = %d, want 200 with the invitation", code)
	}
	for _, path := range []string{"/assets/couple-cover.jpeg", "/assets/AshRan%20Hands.jpeg", "/assets/katrinsong.mp3", "/assets/og-image.jpg"} {
		if code, _, hdr := get(t, srv, path, ""); code != 200 || !strings.Contains(hdr.Get("Cache-Control"), "max-age") {
			t.Errorf("GET %s = %d Cache-Control %q, want 200 and cacheable", path, code, hdr.Get("Cache-Control"))
		}
	}
}

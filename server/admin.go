package main

import (
	"bytes"
	"crypto/subtle"
	_ "embed"
	"encoding/csv"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const adminUser = "admin"

//go:embed admin.tmpl
var adminTmplSrc string

var adminTmpl = template.Must(template.New("admin").Funcs(template.FuncMap{
	"when": func(t time.Time) string { return t.In(ist).Format("2 Jan 2006, 3:04 PM") },
}).Parse(adminTmplSrc))

type admin struct {
	st       *store
	password string
}

type tally struct {
	Question                string
	Ashwatha, Ranjith, Both int
}

type guestPicks struct {
	Name     string // as typed for the quiz
	RSVPName string // from an RSVP sent from the same browser, if any
	Finished time.Time
	Answers  []quizAnswer
}

// answer returns the guest's pick for question, or "" if they didn't see it.
func (g guestPicks) answer(question string) string {
	for _, a := range g.Answers {
		if a.Question == question {
			return a.Answer
		}
	}
	return ""
}

type adminPage struct {
	RSVPs                       []rsvp
	Attending, Declined, Guests int
	Tallies                     []tally
	Picks                       []guestPicks
}

// auth guards next with HTTP Basic Auth.
func (a *admin) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(u), []byte(adminUser))
		passOK := subtle.ConstantTimeCompare([]byte(p), []byte(a.password))
		if !ok || userOK&passOK != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="invitation admin", charset="UTF-8"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	})
}

func (a *admin) page(w http.ResponseWriter, r *http.Request) {
	rsvps, err := a.st.listRSVPs(r.Context())
	if err != nil {
		serverError(w, "list rsvps", err)
		return
	}
	quiz, err := a.st.listQuiz(r.Context())
	if err != nil {
		serverError(w, "list quiz", err)
		return
	}

	data := adminPage{RSVPs: rsvps}
	for _, rec := range rsvps {
		if rec.Attending {
			data.Attending++
			data.Guests += rec.Guests
		} else {
			data.Declined++
		}
	}
	data.Tallies, data.Picks = summarizeQuiz(quiz)

	var buf bytes.Buffer
	if err := adminTmpl.Execute(&buf, data); err != nil {
		serverError(w, "render admin", err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}

// summarizeQuiz counts answers per question and groups each guest's picks,
// both in the order they were first seen.
func summarizeQuiz(rows []quizRow) ([]tally, []guestPicks) {
	var tallies []tally
	tallyIdx := map[string]int{}
	var picks []guestPicks
	picksIdx := map[string]int{}

	for _, q := range rows {
		i, ok := tallyIdx[q.Question]
		if !ok {
			i = len(tallies)
			tallyIdx[q.Question] = i
			tallies = append(tallies, tally{Question: q.Question})
		}
		switch q.Answer {
		case "Ashwatha":
			tallies[i].Ashwatha++
		case "Ranjith":
			tallies[i].Ranjith++
		case "Both":
			tallies[i].Both++
		}

		j, ok := picksIdx[q.GuestToken]
		if !ok {
			j = len(picks)
			picksIdx[q.GuestToken] = j
			// Answers saved before the quiz asked for a name have none.
			name := q.Name
			if name == "" {
				name = q.RSVPNames
			}
			if name == "" {
				name = "Anonymous"
			}
			picks = append(picks, guestPicks{Name: name, RSVPName: q.RSVPNames, Finished: q.CreatedAt})
		}
		picks[j].Answers = append(picks[j].Answers, q.quizAnswer)
	}
	return tallies, picks
}

const csvTime = "2006-01-02 15:04"

func (a *admin) rsvpCSV(w http.ResponseWriter, r *http.Request) {
	rsvps, err := a.st.listRSVPs(r.Context())
	if err != nil {
		serverError(w, "list rsvps", err)
		return
	}

	records := [][]string{{"Name", "Mobile", "Attending", "Guests", "Wish", "Updated (IST)"}}
	for _, rec := range rsvps {
		attending := "No"
		if rec.Attending {
			attending = "Yes"
		}
		records = append(records, []string{
			csvSafe(rec.Name), csvSafe(rec.Mobile), attending, strconv.Itoa(rec.Guests),
			csvSafe(rec.Wish), rec.UpdatedAt.In(ist).Format(csvTime),
		})
	}
	writeCSV(w, "rsvps.csv", records)
}

// quizCSV writes one row per guest with a column per question.
func (a *admin) quizCSV(w http.ResponseWriter, r *http.Request) {
	rows, err := a.st.listQuiz(r.Context())
	if err != nil {
		serverError(w, "list quiz", err)
		return
	}
	tallies, picks := summarizeQuiz(rows)

	header := []string{"Name", "RSVP name", "Finished (IST)"}
	for _, t := range tallies {
		header = append(header, csvSafe(t.Question))
	}
	records := [][]string{header}
	for _, g := range picks {
		rec := []string{csvSafe(g.Name), csvSafe(g.RSVPName), g.Finished.In(ist).Format(csvTime)}
		for _, t := range tallies {
			rec = append(rec, g.answer(t.Question))
		}
		records = append(records, rec)
	}
	writeCSV(w, "quiz.csv", records)
}

func writeCSV(w http.ResponseWriter, filename string, records [][]string) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	if err := cw.WriteAll(records); err != nil {
		serverError(w, "write "+filename, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	_, _ = buf.WriteTo(w)
}

// csvSafe stops spreadsheet apps from treating guest-entered text as a
// formula. It also keeps "+91…" mobiles as text instead of numbers.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func serverError(w http.ResponseWriter, what string, err error) {
	log.Printf("%s: %v", what, err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

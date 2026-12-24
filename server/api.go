package main

import (
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxBody     = 16 << 10
	maxTokenLen = 64
	maxGuests   = 10
	maxAnswers  = 10
	maxNameLen  = 100
	maxWishLen  = 1000
	maxQuestLen = 200
)

// userError is a validation message shown to the guest as-is.
type userError string

func (e userError) Error() string { return string(e) }

const (
	errBadJSON  userError = "Invalid request."
	errBadToken userError = "Invalid guest token."
)

var (
	mobileRe    = regexp.MustCompile(`^\+?[0-9]{10,15}$`)
	quizChoices = map[string]bool{"Ashwatha": true, "Ranjith": true, "Both": true}
)

type api struct{ st *store }

type rsvpRequest struct {
	GuestToken string `json:"guest_token"`
	Name       string `json:"name"`
	Mobile     string `json:"mobile"`
	Attending  *bool  `json:"attending"`
	Guests     int    `json:"guests"`
	Wish       string `json:"wish"`
}

type quizRequest struct {
	GuestToken string       `json:"guest_token"`
	Name       string       `json:"name"`
	Answers    []quizAnswer `json:"answers"`
}

func (a *api) rsvp(w http.ResponseWriter, r *http.Request) {
	var req rsvpRequest
	if err := decode(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	rec, err := req.validate()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := a.st.upsertRSVP(r.Context(), rec); err != nil {
		log.Printf("upsert rsvp: %v", err)
		writeError(w, http.StatusInternalServerError, userError("Could not save your RSVP. Please try again."))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (a *api) quiz(w http.ResponseWriter, r *http.Request) {
	var req quizRequest
	if err := decode(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := req.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := a.st.replaceQuiz(r.Context(), req.GuestToken, req.Name, req.Answers); err != nil {
		log.Printf("replace quiz: %v", err)
		writeError(w, http.StatusInternalServerError, userError("Could not save your answers."))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (req rsvpRequest) validate() (rsvp, error) {
	rec := rsvp{
		GuestToken: strings.TrimSpace(req.GuestToken),
		Name:       strings.TrimSpace(req.Name),
		Mobile:     normalizeMobile(req.Mobile),
		Wish:       strings.TrimSpace(req.Wish),
	}
	switch {
	case utf8.RuneCountInString(rec.GuestToken) > maxTokenLen:
		return rsvp{}, errBadToken
	case rec.Name == "" || utf8.RuneCountInString(rec.Name) > maxNameLen:
		return rsvp{}, userError("Please enter your name.")
	case !mobileRe.MatchString(rec.Mobile):
		return rsvp{}, userError("Please enter a valid mobile number.")
	case req.Attending == nil:
		return rsvp{}, userError("Please tell us if you can attend.")
	case utf8.RuneCountInString(rec.Wish) > maxWishLen:
		return rsvp{}, userError("Your wish is a little too long.")
	}
	rec.Attending = *req.Attending
	if rec.Attending {
		if req.Guests < 1 || req.Guests > maxGuests {
			return rsvp{}, userError("Number of guests must be between 1 and 10.")
		}
		rec.Guests = req.Guests
	}
	return rec, nil
}

// validate checks the request and trims the name in place.
func (req *quizRequest) validate() error {
	if req.GuestToken == "" || utf8.RuneCountInString(req.GuestToken) > maxTokenLen {
		return errBadToken
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || utf8.RuneCountInString(req.Name) > maxNameLen {
		return userError("Please enter your name.")
	}
	if len(req.Answers) == 0 || len(req.Answers) > maxAnswers {
		return userError("Invalid number of answers.")
	}
	for _, ans := range req.Answers {
		if ans.Question == "" || utf8.RuneCountInString(ans.Question) > maxQuestLen {
			return userError("Invalid question.")
		}
		if !quizChoices[ans.Answer] {
			return userError("Invalid answer.")
		}
	}
	return nil
}

// normalizeMobile drops whitespace, dashes and brackets, which people often
// type into phone numbers.
func normalizeMobile(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' || r == '(' || r == ')' {
			return -1
		}
		return r
	}, s)
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBadJSON
	}
	return nil
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

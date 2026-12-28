package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/technician-visit-payout-incentive-engine/internal/payout"
)

const maxBodyBytes = 1 << 20 // 1 MiB: the interface never sends more than a rule set

// Server wires the local web interface and the JSON API over one Store.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time // the clock, read at the moment of each request
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/month", s.handleMonth)
	s.mux.HandleFunc("GET /api/slip", s.handleSlip)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	s.mux.HandleFunc("POST /api/technician", s.handleTechnician)
	s.mux.HandleFunc("POST /api/rules", s.handleRules)
	s.mux.HandleFunc("POST /api/job", s.handleJob)
	s.mux.HandleFunc("POST /api/callback", s.handleCallback)
	s.mux.HandleFunc("POST /api/void", s.handleVoid)
	s.mux.HandleFunc("POST /api/issue", s.handleIssue)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Another site open in the same browser must not be able to write pay
		// records: a cross-site page cannot send application/json without a
		// preflight this server never answers.
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			writeError(w, http.StatusForbidden, errors.New("writes are accepted only from this tool's own page"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// ---------- reads ----------

type entryView struct {
	payout.Entry
	Status payout.Status `json:"status"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	out := map[string]any{"today": payout.Today(now), "dataFile": s.store.Path()}
	s.store.Read(func(b *payout.Book) {
		st := b.Statuses()
		entries := make([]entryView, 0, len(b.Entries))
		for _, e := range b.Entries {
			entries = append(entries, entryView{e, st[e.Seq]})
		}
		issued := make([]map[string]any, 0, len(b.Issued))
		for _, is := range b.Issued {
			issued = append(issued, map[string]any{"no": is.No, "tech": is.Tech, "month": is.Month, "issuedAt": is.IssuedAt, "replaces": is.Replaces, "net": is.Slip.Net})
		}
		var current *payout.RuleSet
		if r := b.RuleFor(payout.Today(now)); r != nil {
			c := *r
			current = &c
		}
		out["settings"] = b.Settings
		out["technicians"] = b.Technicians
		out["rules"] = b.Rules
		out["currentRules"] = current
		out["entries"] = entries
		out["issued"] = issued
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMonth(w http.ResponseWriter, r *http.Request) {
	var out payout.Overview
	var err error
	s.store.Read(func(b *payout.Book) { out, err = b.Month(r.URL.Query().Get("month")) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSlip(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var out payout.Compared
	var err error
	s.store.Read(func(b *payout.Book) { out, err = b.Compare(q.Get("tech"), q.Get("month")) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- writes ----------

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Firm     string `json:"firm"`
		Currency string `json:"currency"`
		WarnPct  string `json:"warnPct"`
	}
	if !decode(w, r, &in) {
		return
	}
	warn, err := payout.ParsePercent(in.WarnPct, "penalty warning")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, func(b *payout.Book) (any, error) {
		err := b.SetSettings(payout.Settings{Firm: in.Firm, Currency: in.Currency, WarnPenaltyBP: warn})
		return b.Settings, err
	})
}

func (s *Server) handleTechnician(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.write(w, func(b *payout.Book) (any, error) { return b.AddTechnician(in.Name, s.now()) })
}

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	var in struct {
		payout.RulesInput
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	var changed []payout.Issued
	err := s.store.Write(func(b *payout.Book) error {
		rs, err := b.ParseRules(in.RulesInput)
		if err != nil {
			return err
		}
		_, changed, err = b.AddRules(rs, in.Confirm, s.now())
		return err
	})
	if errors.Is(err, payout.ErrWouldChangeIssued) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "changed": slipRefs(changed)})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"changed": slipRefs(changed)})
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	var in struct {
		payout.JobInput
		Supersedes int    `json:"supersedes"`
		Reason     string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.writeEntry(w, func(b *payout.Book) (payout.Entry, []payout.Issued, error) {
		now := s.now()
		j, err := b.ParseJob(in.JobInput, payout.Today(now))
		if err != nil {
			return payout.Entry{}, nil, err
		}
		return b.RecordJob(j, in.Supersedes, in.Reason, now)
	})
}

func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	var in payout.CallbackInput
	if !decode(w, r, &in) {
		return
	}
	s.writeEntry(w, func(b *payout.Book) (payout.Entry, []payout.Issued, error) { return b.RecordCallback(in, s.now()) })
}

func (s *Server) handleVoid(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target int    `json:"target"`
		Reason string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.writeEntry(w, func(b *payout.Book) (payout.Entry, []payout.Issued, error) {
		return b.Void(in.Target, in.Reason, s.now())
	})
}

func (s *Server) handleIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Tech  string `json:"tech"`
		Month string `json:"month"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.write(w, func(b *payout.Book) (any, error) { return b.Issue(in.Tech, in.Month, s.now()) })
}

// ---------- helpers ----------

func (s *Server) write(w http.ResponseWriter, fn func(b *payout.Book) (any, error)) {
	var out any
	err := s.store.Write(func(b *payout.Book) error {
		var err error
		out, err = fn(b)
		return err
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) writeEntry(w http.ResponseWriter, fn func(b *payout.Book) (payout.Entry, []payout.Issued, error)) {
	s.write(w, func(b *payout.Book) (any, error) {
		e, changed, err := fn(b)
		return map[string]any{"entry": e, "changed": slipRefs(changed)}, err
	})
}

// slipRefs names issued slips without repeating their contents.
func slipRefs(list []payout.Issued) []string {
	out := []string{}
	for _, is := range list {
		out = append(out, fmt.Sprintf("slip #%d (%s, %s, issued %s)", is.No, is.Slip.TechName, payout.MonthName(is.Month), strings.SplitN(is.IssuedAt, "T", 2)[0]))
	}
	return out
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("could not read the request: %w", err))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

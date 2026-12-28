package payout

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Book is everything the tool keeps: the firm's settings, the technicians, every
// version of the pay rules ever recorded, the append-only log of jobs and
// callbacks, and every payout slip ever issued.
//
// Nothing in Rules, Entries or Issued is ever edited or deleted. A pay rule
// change is a new rule set with its own effective date; a wrong job is put
// right by a new entry that supersedes it; a job that should not be there is
// voided by a new entry. Earnings are always worked out again from the log, so
// there is no stored running total to drift.
type Book struct {
	Settings    Settings     `json:"settings"`
	Technicians []Technician `json:"technicians"`
	Rules       []RuleSet    `json:"rules"`
	Entries     []Entry      `json:"entries"`
	Issued      []Issued     `json:"issued"`
}

// Settings are the firm's own choices.
type Settings struct {
	Firm     string `json:"firm"`
	Currency string `json:"currency"` // INR or PHP; fixed once a rule set exists
	// WarnPenaltyBP flags a slip whose penalties exceed this share of its
	// earnings. 0 turns the flag off. See the README for why 3% is offered.
	WarnPenaltyBP BP `json:"warnPenaltyBP"`
}

// Technician is one person the firm pays.
type Technician struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Added string `json:"added"`
}

// JobRate is the flat pay for one visit of a job type.
type JobRate struct {
	Type string `json:"type"`
	Pay  Paise  `json:"pay"`
}

// Slab pays a flat amount for a job whose distance is at most UpTo, inclusive.
type Slab struct {
	UpTo Tenths `json:"upTo"`
	Pay  Paise  `json:"pay"`
}

// RuleSet is one version of the pay rules. It governs every job closed on or
// after EffectiveFrom until a rule set with a later effective date takes over.
type RuleSet struct {
	Version       int    `json:"version"`
	EffectiveFrom Date   `json:"effectiveFrom"`
	RecordedAt    string `json:"recordedAt"`
	Note          string `json:"note"`
	// Base is the fixed monthly pay per technician ID. A technician missing
	// here gets no base pay in a month this rule set governs.
	Base               map[string]Paise `json:"base"`
	Rates              []JobRate        `json:"rates"`
	Slabs              []Slab           `json:"slabs"` // ascending by UpTo
	BeyondPerKm        Paise            `json:"beyondPerKm"`
	PartsBP            BP               `json:"partsBP"`
	AMCBP              BP               `json:"amcBP"`
	CallbackPenalty    Paise            `json:"callbackPenalty"`
	CallbackWindowDays int              `json:"callbackWindowDays"`
	NoShowPenalty      Paise            `json:"noShowPenalty"`
}

// Job is one closed job as the firm recorded it.
type Job struct {
	ID     string `json:"id"`
	Tech   string `json:"tech"`
	Type   string `json:"type"`
	Closed Date   `json:"closed"`
	NoShow bool   `json:"noShow"` // the technician did not turn up
	Km     Tenths `json:"km"`
	Parts  Paise  `json:"parts"` // parts sold, the amount commission is paid on
	AMC    Paise  `json:"amc"`   // AMC contract sold, the amount commission is paid on
	Note   string `json:"note"`
}

// Callback is a customer calling back about a job already closed.
type Callback struct {
	JobID string `json:"jobId"`
	Date  Date   `json:"date"`
	Note  string `json:"note"`
}

// Entry kinds.
const (
	KindJob      = "job"
	KindCallback = "callback"
	KindVoid     = "void"
)

// Entry is one line of the append-only log.
type Entry struct {
	Seq        int       `json:"seq"`
	Kind       string    `json:"kind"`
	RecordedAt string    `json:"recordedAt"`
	Supersedes int       `json:"supersedes,omitempty"` // a job correction: the entry it replaces
	Voids      int       `json:"voids,omitempty"`      // a void: the entry it cancels
	Reason     string    `json:"reason,omitempty"`
	Job        *Job      `json:"job,omitempty"`
	Callback   *Callback `json:"callback,omitempty"`
}

// Issued is a payout slip as it was handed over, frozen.
type Issued struct {
	No       int    `json:"no"`
	Tech     string `json:"tech"`
	Month    string `json:"month"`
	IssuedAt string `json:"issuedAt"`
	Replaces int    `json:"replaces,omitempty"`
	Slip     Slip   `json:"slip"`
}

// New is an empty book.
func New() *Book {
	// 3%: India's Code on Wages s.19(4) cap on fines in a wage period (README).
	return &Book{Settings: Settings{Currency: "INR", WarnPenaltyBP: 300}}
}

// Normalise makes nil slices empty so a loaded file and a fresh book behave alike.
func (b *Book) Normalise() {
	if b.Technicians == nil {
		b.Technicians = []Technician{}
	}
	if b.Rules == nil {
		b.Rules = []RuleSet{}
	}
	if b.Entries == nil {
		b.Entries = []Entry{}
	}
	if b.Issued == nil {
		b.Issued = []Issued{}
	}
	if b.Settings.Currency == "" {
		b.Settings.Currency = "INR"
	}
}

func stamp(now time.Time) string { return now.Format(time.RFC3339) }

// ---------- settings and technicians ----------

// SetSettings changes the firm name, currency and penalty warning.
func (b *Book) SetSettings(s Settings) error {
	s.Firm = strings.TrimSpace(s.Firm)
	if s.Currency != "INR" && s.Currency != "PHP" {
		return fmt.Errorf("currency %q is not INR or PHP", s.Currency)
	}
	if s.Currency != b.Settings.Currency && len(b.Rules) > 0 {
		return errors.New("the currency cannot change once pay rules are recorded: every amount already recorded would be relabelled")
	}
	if s.WarnPenaltyBP < 0 || s.WarnPenaltyBP > 10000 {
		return errors.New("the penalty warning must be between 0% and 100%")
	}
	b.Settings = s
	return nil
}

// Tech finds a technician by ID.
func (b *Book) Tech(id string) (Technician, bool) {
	for _, t := range b.Technicians {
		if t.ID == id {
			return t, true
		}
	}
	return Technician{}, false
}

// AddTechnician adds a person, refusing a name that matches an existing one
// once case, spaces and punctuation are ignored ("Asha Rao" and "asha.rao").
func (b *Book) AddTechnician(name string, now time.Time) (Technician, error) {
	name = strings.Join(strings.Fields(name), " ")
	if Key(name) == "" {
		return Technician{}, errors.New("a technician needs a name")
	}
	for _, t := range b.Technicians {
		if Key(t.Name) == Key(name) {
			return Technician{}, fmt.Errorf("%q is already on the list as %q (%s): if they are two people, add something that tells them apart, such as a surname or an employee number", name, t.Name, t.ID)
		}
	}
	t := Technician{ID: fmt.Sprintf("T%d", len(b.Technicians)+1), Name: name, Added: stamp(now)}
	b.Technicians = append(b.Technicians, t)
	return t, nil
}

// ---------- rules ----------

// RuleFor is the rule set governing date d: the one with the latest effective
// date on or before d, and among those effective the same day, the one
// recorded last. Nil if no rule set had taken effect by d.
func (b *Book) RuleFor(d Date) *RuleSet {
	var best *RuleSet
	for i := range b.Rules {
		r := &b.Rules[i]
		if r.EffectiveFrom > d {
			continue
		}
		if best == nil || r.EffectiveFrom > best.EffectiveFrom || (r.EffectiveFrom == best.EffectiveFrom && r.Version > best.Version) {
			best = r
		}
	}
	return best
}

// Rate finds the visit pay for a job type, matching without case, spaces or punctuation.
func (r *RuleSet) Rate(jobType string) (JobRate, bool) {
	for _, jr := range r.Rates {
		if Key(jr.Type) == Key(jobType) {
			return jr, true
		}
	}
	return JobRate{}, false
}

// DistancePay is what a job of distance d earns for distance under r, and how.
func (r *RuleSet) DistancePay(d Tenths) (Paise, string) {
	if len(r.Slabs) == 0 {
		if d == 0 {
			return 0, "no distance recorded; these rules pay no distance"
		}
		return 0, fmt.Sprintf("%s: these rules have no distance slabs, so distance is not paid", d)
	}
	for i, s := range r.Slabs {
		if d <= s.UpTo {
			from := "0"
			if i > 0 {
				from = "over " + strings.TrimSuffix(r.Slabs[i-1].UpTo.String(), " km")
			}
			return s.Pay, fmt.Sprintf("%s falls in the slab %s up to %s (inclusive): flat %s", d, from, s.UpTo, s.Pay)
		}
	}
	top := r.Slabs[len(r.Slabs)-1]
	excess := d - top.UpTo
	extra := PerKm(r.BeyondPerKm, excess)
	return top.Pay + extra, fmt.Sprintf("%s is past the top slab (up to %s, %s) by %s; %s x %s per km = %s; total %s",
		d, top.UpTo, top.Pay, excess, excess, r.BeyondPerKm, extra, top.Pay+extra)
}

// RulesInput is a rule set as typed into the form: every number is text, read
// by the strict parsers here and nowhere else.
type RulesInput struct {
	EffectiveFrom      string                       `json:"effectiveFrom"`
	Note               string                       `json:"note"`
	Base               map[string]string            `json:"base"`
	Rates              []struct{ Type, Pay string } `json:"rates"`
	Slabs              []struct{ UpTo, Pay string } `json:"slabs"`
	BeyondPerKm        string                       `json:"beyondPerKm"`
	PartsPct           string                       `json:"partsPct"`
	AMCPct             string                       `json:"amcPct"`
	CallbackPenalty    string                       `json:"callbackPenalty"`
	CallbackWindowDays string                       `json:"callbackWindowDays"`
	NoShowPenalty      string                       `json:"noShowPenalty"`
}

// ParseRules checks a typed rule set against the technicians on the book.
func (b *Book) ParseRules(in RulesInput) (RuleSet, error) {
	var r RuleSet
	var err error
	if r.EffectiveFrom, err = ParseDate(in.EffectiveFrom, "effective from"); err != nil {
		return r, err
	}
	r.Note = strings.TrimSpace(in.Note)
	r.Base = map[string]Paise{}
	for id, raw := range in.Base {
		t, ok := b.Tech(id)
		if !ok {
			return r, fmt.Errorf("base pay names technician %q, who is not on the list", id)
		}
		if strings.TrimSpace(raw) == "" {
			continue // blank: no base pay for this person under these rules
		}
		if r.Base[id], err = ParseMoney(raw, "base pay for "+t.Name); err != nil {
			return r, err
		}
	}
	seen := map[string]string{}
	for _, jr := range in.Rates {
		name := strings.Join(strings.Fields(jr.Type), " ")
		if name == "" && strings.TrimSpace(jr.Pay) == "" {
			continue
		}
		if Key(name) == "" {
			return r, fmt.Errorf("a visit rate of %q has no job type", jr.Pay)
		}
		if other, dup := seen[Key(name)]; dup {
			return r, fmt.Errorf("job types %q and %q are the same once case, spaces and punctuation are ignored: keep one", other, name)
		}
		seen[Key(name)] = name
		pay, err := ParseMoney(jr.Pay, "visit pay for "+name)
		if err != nil {
			return r, err
		}
		r.Rates = append(r.Rates, JobRate{Type: name, Pay: pay})
	}
	if len(r.Rates) == 0 {
		return r, errors.New("the rules need at least one job type with its visit pay")
	}
	for _, s := range in.Slabs {
		if strings.TrimSpace(s.UpTo) == "" && strings.TrimSpace(s.Pay) == "" {
			continue
		}
		upTo, err := ParseKm(s.UpTo, "slab upper limit")
		if err != nil {
			return r, err
		}
		pay, err := ParseMoney(s.Pay, fmt.Sprintf("pay for the slab up to %s", upTo))
		if err != nil {
			return r, err
		}
		r.Slabs = append(r.Slabs, Slab{UpTo: upTo, Pay: pay})
	}
	sort.SliceStable(r.Slabs, func(i, j int) bool { return r.Slabs[i].UpTo < r.Slabs[j].UpTo })
	for i := 1; i < len(r.Slabs); i++ {
		if r.Slabs[i].UpTo == r.Slabs[i-1].UpTo {
			return r, fmt.Errorf("two distance slabs both end at %s", r.Slabs[i].UpTo)
		}
	}
	if r.BeyondPerKm, err = ParseMoney(in.BeyondPerKm, "pay per km past the top slab"); err != nil {
		return r, err
	}
	if r.PartsBP, err = ParsePercent(in.PartsPct, "parts commission"); err != nil {
		return r, err
	}
	if r.AMCBP, err = ParsePercent(in.AMCPct, "AMC commission"); err != nil {
		return r, err
	}
	if r.CallbackPenalty, err = ParseMoney(in.CallbackPenalty, "callback penalty"); err != nil {
		return r, err
	}
	days, err := parseFixed(in.CallbackWindowDays, "callback window", 0)
	if err != nil {
		return r, err
	}
	if days > 365 {
		return r, fmt.Errorf("a callback window of %d days is more than a year", days)
	}
	r.CallbackWindowDays = int(days)
	if r.NoShowPenalty, err = ParseMoney(in.NoShowPenalty, "no-show penalty"); err != nil {
		return r, err
	}
	return r, nil
}

// AddRules records a new version of the pay rules. If it would change a slip
// already issued, it is refused unless confirm is set, and the slips it would
// change are returned so the user sees them before saving.
func (b *Book) AddRules(r RuleSet, confirm bool, now time.Time) (RuleSet, []Issued, error) {
	r.Version = len(b.Rules) + 1
	r.RecordedAt = stamp(now)
	before := b.clone()
	b.Rules = append(b.Rules, r)
	changed := b.newlyChanged(before)
	if len(changed) > 0 && !confirm {
		b.Rules = b.Rules[:len(b.Rules)-1]
		return r, changed, ErrWouldChangeIssued
	}
	return r, changed, nil
}

// ErrWouldChangeIssued means saving would make an issued slip out of date.
var ErrWouldChangeIssued = errors.New("these rules would change payout slips that have already been issued")

// ---------- the log ----------

// Status of a log entry: live, superseded or voided, and by which entry.
type Status struct {
	State string `json:"state"` // live, superseded, voided
	By    int    `json:"by,omitempty"`
}

// Statuses derives each entry's status from the whole log. It depends only on
// which entries exist, not on the order they sit in, so a correction recorded
// late gives the same result as one recorded in order.
func (b *Book) Statuses() map[int]Status {
	out := map[int]Status{}
	for _, e := range b.Entries {
		if _, set := out[e.Seq]; !set {
			out[e.Seq] = Status{State: "live"}
		}
	}
	for _, e := range b.Entries {
		if e.Supersedes != 0 {
			out[e.Supersedes] = Status{State: "superseded", By: e.Seq}
		}
	}
	for _, e := range b.Entries {
		if e.Voids != 0 {
			out[e.Voids] = Status{State: "voided", By: e.Seq}
		}
	}
	return out
}

func (b *Book) entry(seq int) (Entry, bool) {
	for _, e := range b.Entries {
		if e.Seq == seq {
			return e, true
		}
	}
	return Entry{}, false
}

// LiveJobs are the current version of every job that has not been voided.
func (b *Book) LiveJobs() []Job {
	st := b.Statuses()
	var out []Job
	for _, e := range b.Entries {
		if e.Kind == KindJob && st[e.Seq].State == "live" {
			out = append(out, *e.Job)
		}
	}
	return out
}

// liveJob finds the live job whose ID matches id once normalised.
func (b *Book) liveJob(id string) (Job, int, bool) {
	st := b.Statuses()
	for _, e := range b.Entries {
		if e.Kind == KindJob && st[e.Seq].State == "live" && Key(e.Job.ID) == Key(id) {
			return *e.Job, e.Seq, true
		}
	}
	return Job{}, 0, false
}

// JobInput is a job as typed into the form.
type JobInput struct {
	ID     string `json:"id"`
	Tech   string `json:"tech"`
	Type   string `json:"type"`
	Closed string `json:"closed"`
	NoShow bool   `json:"noShow"`
	Km     string `json:"km"`
	Parts  string `json:"parts"`
	AMC    string `json:"amc"`
	Note   string `json:"note"`
}

// ParseJob checks a typed job. today is the date at the moment of saving.
func (b *Book) ParseJob(in JobInput, today Date) (Job, error) {
	j := Job{ID: strings.TrimSpace(in.ID), Type: strings.Join(strings.Fields(in.Type), " "), NoShow: in.NoShow, Note: strings.TrimSpace(in.Note)}
	if Key(j.ID) == "" {
		return j, errors.New("a job needs its job or ticket number")
	}
	t, ok := b.Tech(in.Tech)
	if !ok {
		return j, errors.New("choose the technician who closed the job")
	}
	j.Tech = t.ID
	if Key(j.Type) == "" {
		return j, errors.New("a job needs its job type")
	}
	var err error
	if j.Closed, err = ParseDate(in.Closed, "closed on"); err != nil {
		return j, err
	}
	if j.Closed > today {
		return j, fmt.Errorf("closed on %s is after today (%s): record a job once it is closed", j.Closed, today)
	}
	for _, f := range []struct {
		raw string
		set func(string) error
	}{
		{in.Km, func(s string) (e error) { j.Km, e = ParseKm(s, "distance"); return }},
		{in.Parts, func(s string) (e error) { j.Parts, e = ParseMoney(s, "parts sold"); return }},
		{in.AMC, func(s string) (e error) { j.AMC, e = ParseMoney(s, "AMC sold"); return }},
	} {
		raw := f.raw
		if strings.TrimSpace(raw) == "" {
			raw = "0"
		}
		if err := f.set(raw); err != nil {
			return j, err
		}
	}
	if j.NoShow && (j.Km != 0 || j.Parts != 0 || j.AMC != 0) {
		return j, errors.New("a no-show has no distance, parts or AMC sale: the technician did not attend. If they did attend, untick no-show")
	}
	return j, nil
}

// RecordJob appends a job. supersedes is 0 for a new job, or the entry number
// of the live job it corrects, in which case a reason is required. It returns
// any issued slip that the save has made out of date.
func (b *Book) RecordJob(j Job, supersedes int, reason string, now time.Time) (Entry, []Issued, error) {
	reason = strings.TrimSpace(reason)
	st := b.Statuses()
	if supersedes != 0 {
		target, ok := b.entry(supersedes)
		if !ok || target.Kind != KindJob {
			return Entry{}, nil, fmt.Errorf("entry #%d is not a job", supersedes)
		}
		if s := st[supersedes]; s.State != "live" {
			return Entry{}, nil, fmt.Errorf("entry #%d is already %s by #%d: correct the current version instead", supersedes, s.State, s.By)
		}
		if reason == "" {
			return Entry{}, nil, errors.New("say why the job is being corrected: the reason is kept beside the correction")
		}
	}
	for _, e := range b.Entries {
		if e.Kind == KindJob && e.Seq != supersedes && st[e.Seq].State == "live" && Key(e.Job.ID) == Key(j.ID) {
			return Entry{}, nil, fmt.Errorf("job %q is already recorded as %q (entry #%d, closed %s): paying it twice is the mistake this refuses. To change it, correct entry #%d", j.ID, e.Job.ID, e.Seq, e.Job.Closed, e.Seq)
		}
	}
	e := Entry{Kind: KindJob, Supersedes: supersedes, Reason: reason, Job: &j}
	return b.appendEntry(e, now)
}

// CallbackInput is a callback as typed into the form.
type CallbackInput struct {
	JobID string `json:"jobId"`
	Date  string `json:"date"`
	Note  string `json:"note"`
}

// RecordCallback appends a callback against a live job.
func (b *Book) RecordCallback(in CallbackInput, now time.Time) (Entry, []Issued, error) {
	job, _, ok := b.liveJob(in.JobID)
	if !ok {
		return Entry{}, nil, fmt.Errorf("no current job matches %q: record the original job first", strings.TrimSpace(in.JobID))
	}
	d, err := ParseDate(in.Date, "callback date")
	if err != nil {
		return Entry{}, nil, err
	}
	if today := Today(now); d > today {
		return Entry{}, nil, fmt.Errorf("callback date %s is after today (%s)", d, today)
	}
	if d < job.Closed {
		return Entry{}, nil, fmt.Errorf("callback date %s is before job %s was closed on %s", d, job.ID, job.Closed)
	}
	cb := Callback{JobID: job.ID, Date: d, Note: strings.TrimSpace(in.Note)}
	return b.appendEntry(Entry{Kind: KindCallback, Callback: &cb}, now)
}

// Void appends an entry cancelling a live job or callback.
func (b *Book) Void(target int, reason string, now time.Time) (Entry, []Issued, error) {
	reason = strings.TrimSpace(reason)
	e, ok := b.entry(target)
	if !ok || e.Kind == KindVoid {
		return Entry{}, nil, fmt.Errorf("entry #%d is not a job or a callback", target)
	}
	if s := b.Statuses()[target]; s.State != "live" {
		return Entry{}, nil, fmt.Errorf("entry #%d is already %s by #%d", target, s.State, s.By)
	}
	if reason == "" {
		return Entry{}, nil, errors.New("say why it is being voided: the reason is kept in the log")
	}
	return b.appendEntry(Entry{Kind: KindVoid, Voids: target, Reason: reason}, now)
}

func (b *Book) appendEntry(e Entry, now time.Time) (Entry, []Issued, error) {
	before := b.clone()
	e.Seq = len(b.Entries) + 1
	e.RecordedAt = stamp(now)
	b.Entries = append(b.Entries, e)
	return e, b.newlyChanged(before), nil
}

// clone is a shallow copy good enough to work slips out from: the slices are
// copied, and nothing in them is changed in place anywhere in this package.
func (b *Book) clone() *Book {
	c := *b
	c.Rules = append([]RuleSet(nil), b.Rules...)
	c.Entries = append([]Entry(nil), b.Entries...)
	c.Issued = append([]Issued(nil), b.Issued...)
	return &c
}

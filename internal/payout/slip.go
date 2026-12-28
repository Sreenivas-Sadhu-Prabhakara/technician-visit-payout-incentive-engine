package payout

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"time"
)

// Line is one line of a payout slip: what it is for, how it was worked out,
// and the rule version that set the rate. Penalties carry a negative Amount.
type Line struct {
	Date   Date   `json:"date"`
	JobID  string `json:"jobId,omitempty"`
	What   string `json:"what"`
	How    string `json:"how"`
	Rules  int    `json:"rules"`
	Amount Paise  `json:"amount"`
}

// Slip is a technician's pay for one calendar month, worked out from the log.
type Slip struct {
	Tech      string `json:"tech"`
	TechName  string `json:"techName"`
	Month     string `json:"month"`
	MonthName string `json:"monthName"`
	Currency  string `json:"currency"`
	Lines     []Line `json:"lines"`
	Earnings  Paise  `json:"earnings"`
	Penalties Paise  `json:"penalties"` // a positive amount, the sum of the negative lines
	Net       Paise  `json:"net"`
	// Problems stop the slip being issued: a job that could not be priced.
	Problems []string `json:"problems"`
	// Notes are things not counted, said aloud so that nothing missing looks
	// like nothing owed.
	Notes     []string `json:"notes"`
	Jobs      int      `json:"jobs"`
	NoShows   int      `json:"noShows"`
	Callbacks int      `json:"callbacks"`
	// OverWarn is set when penalties exceed WarnBP of earnings.
	WarnBP   BP   `json:"warnBP"`
	OverWarn bool `json:"overWarn"`
	Negative bool `json:"negative"`
}

// Incomplete reports whether some part of the pay could not be worked out.
func (s Slip) Incomplete() bool { return len(s.Problems) > 0 }

// Slip works out one technician's pay for a YYYY-MM month.
//
// Base pay comes from the rule set in force on the first day of the month.
// Each job is priced by the rule set in force on the day it closed. A callback
// penalty is charged to the technician who closed the original job, in the
// month the callback came in, under the rules that governed the original job,
// and at most once per job.
func (b *Book) Slip(techID, month string) (Slip, error) {
	month, err := ParseMonth(month)
	if err != nil {
		return Slip{}, err
	}
	t, ok := b.Tech(techID)
	if !ok {
		return Slip{}, fmt.Errorf("technician %q is not on the list", techID)
	}
	s := Slip{Tech: t.ID, TechName: t.Name, Month: month, MonthName: MonthName(month), Currency: b.Settings.Currency,
		Lines: []Line{}, Problems: []string{}, Notes: []string{}, WarnBP: b.Settings.WarnPenaltyBP}

	first := FirstDay(month)
	if r := b.RuleFor(first); r == nil {
		s.Problems = append(s.Problems, fmt.Sprintf("No pay rules were in force on %s, so base pay for %s is not worked out. Record rules effective on or before that date.", first, s.MonthName))
	} else if base, has := r.Base[t.ID]; has {
		s.Lines = append(s.Lines, Line{Date: first, What: "Base pay for " + s.MonthName,
			How: fmt.Sprintf("monthly base under rules v%d, in force on %s; not prorated for part months", r.Version, first), Rules: r.Version, Amount: base})
	} else {
		s.Notes = append(s.Notes, fmt.Sprintf("Rules v%d (in force on %s) set no base pay for %s, so none is paid. If they should have base pay, record new rules that include it.", r.Version, first, t.Name))
	}

	// Jobs closed this month, in date order then by job number.
	var jobs []Job
	for _, j := range b.LiveJobs() {
		if j.Tech == t.ID && j.Closed.Month() == month {
			jobs = append(jobs, j)
		}
	}
	sort.SliceStable(jobs, func(i, k int) bool {
		if jobs[i].Closed != jobs[k].Closed {
			return jobs[i].Closed < jobs[k].Closed
		}
		return Key(jobs[i].ID) < Key(jobs[k].ID)
	})
	for _, j := range jobs {
		s.Jobs++
		r := b.RuleFor(j.Closed)
		if r == nil {
			s.Problems = append(s.Problems, fmt.Sprintf("Job %s closed on %s, before any pay rules took effect: it is not priced.", j.ID, j.Closed))
			continue
		}
		add := func(what, how string, amt Paise) {
			s.Lines = append(s.Lines, Line{Date: j.Closed, JobID: j.ID, What: what, How: how, Rules: r.Version, Amount: amt})
		}
		if j.NoShow {
			s.NoShows++
			add("No-show penalty", fmt.Sprintf("did not attend a %s job; penalty under rules v%d; no visit or distance pay", j.Type, r.Version), -r.NoShowPenalty)
			continue
		}
		jr, ok := r.Rate(j.Type)
		if !ok {
			s.Problems = append(s.Problems, fmt.Sprintf("Job %s (%s, closed %s): rules v%d have no visit rate for %q, so the whole job is not priced. Record rules that include this job type, or correct the job's type.", j.ID, j.Type, j.Closed, r.Version, j.Type))
			continue
		}
		add("Visit: "+jr.Type, fmt.Sprintf("flat visit rate under rules v%d", r.Version), jr.Pay)
		pay, how := r.DistancePay(j.Km)
		add("Distance", how, pay)
		if j.Parts > 0 {
			c := ApplyBP(j.Parts, r.PartsBP)
			add("Parts commission", fmt.Sprintf("%s of parts sold %s = %s (rounded half up to the paisa/centavo)", r.PartsBP, j.Parts, c), c)
		}
		if j.AMC > 0 {
			c := ApplyBP(j.AMC, r.AMCBP)
			add("AMC commission", fmt.Sprintf("%s of AMC sold %s = %s (rounded half up to the paisa/centavo)", r.AMCBP, j.AMC, c), c)
		}
	}

	b.callbackLines(&s, t)
	b.correctionNotes(&s, t, month)

	for _, l := range s.Lines {
		if l.Amount < 0 {
			s.Penalties -= l.Amount
		} else {
			s.Earnings += l.Amount
		}
	}
	s.Net = s.Earnings - s.Penalties
	s.Negative = s.Net < 0
	if s.WarnBP > 0 && s.Penalties > 0 && int64(s.Penalties)*10000 > int64(s.Earnings)*int64(s.WarnBP) {
		s.OverWarn = true
	}
	return s, nil
}

// callbackLines adds the callback penalties that fall to t in s.Month.
func (b *Book) callbackLines(s *Slip, t Technician) {
	st := b.Statuses()
	type cb struct {
		seq int
		c   Callback
	}
	byJob := map[string][]cb{}
	for _, e := range b.Entries {
		if e.Kind == KindCallback && st[e.Seq].State == "live" {
			byJob[Key(e.Callback.JobID)] = append(byJob[Key(e.Callback.JobID)], cb{e.Seq, *e.Callback})
		}
	}
	keys := make([]string, 0, len(byJob))
	for k := range byJob {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		job, _, ok := b.liveJob(k)
		if !ok || job.Tech != t.ID {
			continue // unattributable callbacks are reported on the month overview
		}
		list := byJob[k]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].c.Date != list[j].c.Date {
				return list[i].c.Date < list[j].c.Date
			}
			return list[i].seq < list[j].seq
		})
		r := b.RuleFor(job.Closed)
		penalised := -1
		if r != nil && !job.NoShow {
			for i, c := range list {
				if d := c.c.Date.DaysAfter(job.Closed); d >= 0 && d <= r.CallbackWindowDays {
					penalised = i
					break
				}
			}
		}
		for i, c := range list {
			if c.c.Date.Month() != s.Month {
				continue
			}
			s.Callbacks++
			days := c.c.Date.DaysAfter(job.Closed)
			switch {
			case r == nil:
				s.Problems = append(s.Problems, fmt.Sprintf("Callback on job %s (%s): the job closed on %s, before any pay rules took effect, so whether a penalty applies is not worked out.", job.ID, c.c.Date, job.Closed))
			case days < 0: // the job's close date was corrected to after the callback
				s.Problems = append(s.Problems, fmt.Sprintf("Callback on job %s is dated %s, before the job's current close date of %s, so whether a penalty applies is not worked out. Void the callback, or correct the job's close date.", job.ID, c.c.Date, job.Closed))
			case job.NoShow:
				s.Notes = append(s.Notes, fmt.Sprintf("Callback on job %s on %s: no callback penalty, because the job is a no-show and its no-show penalty already applies.", job.ID, c.c.Date))
			case i == penalised:
				s.Lines = append(s.Lines, Line{Date: c.c.Date, JobID: job.ID, What: "Callback penalty",
					How:   fmt.Sprintf("customer called back %d day(s) after the job closed on %s; within the %d-day window of rules v%d, which governed the job", days, job.Closed, r.CallbackWindowDays, r.Version),
					Rules: r.Version, Amount: -r.CallbackPenalty})
			case days > r.CallbackWindowDays:
				s.Notes = append(s.Notes, fmt.Sprintf("Callback on job %s on %s came %d day(s) after it closed on %s, outside the %d-day window of rules v%d: no penalty.", job.ID, c.c.Date, days, job.Closed, r.CallbackWindowDays, r.Version))
			default:
				s.Notes = append(s.Notes, fmt.Sprintf("Callback on job %s on %s: the job was already penalised once, for the callback on %s. One penalty per job.", job.ID, c.c.Date, list[penalised].c.Date))
			}
		}
	}
}

// correctionNotes says how many of t's job entries this month were replaced or voided.
func (b *Book) correctionNotes(s *Slip, t Technician, month string) {
	st := b.Statuses()
	var corrected, voided int
	for _, e := range b.Entries {
		if e.Kind != KindJob || e.Job.Tech != t.ID || e.Job.Closed.Month() != month {
			continue
		}
		switch st[e.Seq].State {
		case "superseded":
			corrected++
		case "voided":
			voided++
		}
	}
	if corrected > 0 || voided > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d earlier version(s) of jobs in this month were corrected and %d job(s) voided; only the current versions are counted. The job log shows each with its reason.", corrected, voided))
	}
}

// sameSlip is whether two slips pay the same lines and the same totals.
func sameSlip(a, b Slip) bool {
	return a.Net == b.Net && a.Earnings == b.Earnings && a.Penalties == b.Penalties &&
		reflect.DeepEqual(a.Lines, b.Lines) && reflect.DeepEqual(a.Problems, b.Problems)
}

// LatestIssued is the most recent slip issued for a technician and month.
func (b *Book) LatestIssued(techID, month string) (Issued, bool) {
	var out Issued
	found := false
	for _, is := range b.Issued {
		if is.Tech == techID && is.Month == month && (!found || is.No > out.No) {
			out, found = is, true
		}
	}
	return out, found
}

// Compared is a slip as it stands now beside the last one issued.
type Compared struct {
	Slip    Slip    `json:"slip"`
	Issued  *Issued `json:"issued,omitempty"`
	Changed bool    `json:"changed"`
	Delta   Paise   `json:"delta"` // now minus issued, in net pay
}

// Compare works out the slip and sets it beside the last one issued.
func (b *Book) Compare(techID, month string) (Compared, error) {
	s, err := b.Slip(techID, month)
	if err != nil {
		return Compared{}, err
	}
	c := Compared{Slip: s}
	if is, ok := b.LatestIssued(techID, s.Month); ok {
		c.Issued = &is
		c.Changed = !sameSlip(s, is.Slip)
		c.Delta = s.Net - is.Slip.Net
	}
	return c, nil
}

// Issue freezes the slip as it stands. An incomplete slip cannot be issued,
// and re-issuing an unchanged slip is refused. A revised slip names the one it
// replaces.
func (b *Book) Issue(techID, month string, now time.Time) (Issued, error) {
	c, err := b.Compare(techID, month)
	if err != nil {
		return Issued{}, err
	}
	if c.Slip.Incomplete() {
		return Issued{}, errors.New("this slip cannot be issued while part of the pay is not worked out: fix the problems listed on it first")
	}
	is := Issued{No: len(b.Issued) + 1, Tech: c.Slip.Tech, Month: c.Slip.Month, IssuedAt: stamp(now), Slip: c.Slip}
	if c.Issued != nil {
		if !c.Changed {
			return Issued{}, fmt.Errorf("slip #%d issued %s already says exactly this: nothing to re-issue", c.Issued.No, c.Issued.IssuedAt)
		}
		is.Replaces = c.Issued.No
	}
	b.Issued = append(b.Issued, is)
	return is, nil
}

// newlyChanged lists the latest issued slips that matched their working-out
// in before but no longer match it in b.
func (b *Book) newlyChanged(before *Book) []Issued {
	out := []Issued{}
	for _, is := range b.Issued {
		latest, _ := b.LatestIssued(is.Tech, is.Month)
		if latest.No != is.No {
			continue
		}
		was, err1 := before.Slip(is.Tech, is.Month)
		now, err2 := b.Slip(is.Tech, is.Month)
		if err1 != nil || err2 != nil {
			continue
		}
		if sameSlip(was, is.Slip) && !sameSlip(now, is.Slip) {
			out = append(out, is)
		}
	}
	return out
}

// TechSummary is one row of the month overview.
type TechSummary struct {
	Tech       string  `json:"tech"`
	Name       string  `json:"name"`
	Jobs       int     `json:"jobs"`
	Earnings   Paise   `json:"earnings"`
	Penalties  Paise   `json:"penalties"`
	Net        Paise   `json:"net"`
	Incomplete bool    `json:"incomplete"`
	OverWarn   bool    `json:"overWarn"`
	Negative   bool    `json:"negative"`
	Issued     *Issued `json:"issued,omitempty"`
	Changed    bool    `json:"changed"`
}

// Overview is the whole firm's month.
type Overview struct {
	Month      string        `json:"month"`
	MonthName  string        `json:"monthName"`
	Currency   string        `json:"currency"`
	Rows       []TechSummary `json:"rows"`
	TotalNet   Paise         `json:"totalNet"`
	Incomplete int           `json:"incomplete"`
	Problems   []string      `json:"problems"` // callbacks that land on nobody
}

// Month is the overview of every technician's pay for a month.
func (b *Book) Month(month string) (Overview, error) {
	month, err := ParseMonth(month)
	if err != nil {
		return Overview{}, err
	}
	o := Overview{Month: month, MonthName: MonthName(month), Currency: b.Settings.Currency, Rows: []TechSummary{}, Problems: []string{}}
	for _, t := range b.Technicians {
		c, err := b.Compare(t.ID, month)
		if err != nil {
			return Overview{}, err
		}
		row := TechSummary{Tech: t.ID, Name: t.Name, Jobs: c.Slip.Jobs, Earnings: c.Slip.Earnings, Penalties: c.Slip.Penalties,
			Net: c.Slip.Net, Incomplete: c.Slip.Incomplete(), OverWarn: c.Slip.OverWarn, Negative: c.Slip.Negative, Issued: c.Issued, Changed: c.Changed}
		if row.Incomplete {
			o.Incomplete++
		}
		o.TotalNet += row.Net
		o.Rows = append(o.Rows, row)
	}
	st := b.Statuses()
	for _, e := range b.Entries {
		if e.Kind == KindCallback && st[e.Seq].State == "live" && e.Callback.Date.Month() == month {
			if _, _, ok := b.liveJob(e.Callback.JobID); !ok {
				o.Problems = append(o.Problems, fmt.Sprintf("Callback #%d on %s refers to job %s, which has since been voided or renumbered, so it is charged to nobody. Void the callback or record it against the current job number.", e.Seq, e.Callback.Date, e.Callback.JobID))
			}
		}
	}
	return o, nil
}

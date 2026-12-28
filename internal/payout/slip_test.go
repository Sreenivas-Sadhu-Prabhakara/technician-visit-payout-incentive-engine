package payout

import (
	"encoding/json"
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"
)

var clock = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func mustRules(t *testing.T, b *Book, in RulesInput) RuleSet {
	t.Helper()
	r, err := b.ParseRules(in)
	if err != nil {
		t.Fatalf("ParseRules: %v", err)
	}
	r, _, err = b.AddRules(r, true, clock)
	if err != nil {
		t.Fatalf("AddRules: %v", err)
	}
	return r
}

func baseRules(from string, base map[string]string) RulesInput {
	in := RulesInput{EffectiveFrom: from, Base: base, BeyondPerKm: "8", PartsPct: "5", AMCPct: "10",
		CallbackPenalty: "200", CallbackWindowDays: "7", NoShowPenalty: "300"}
	in.Rates = []struct{ Type, Pay string }{{"Installation", "400"}, {"Repair", "250"}}
	in.Slabs = []struct{ UpTo, Pay string }{{"5", "0"}, {"15", "60"}, {"30", "150"}}
	return in
}

func mustJob(t *testing.T, b *Book, in JobInput) Entry {
	t.Helper()
	j, err := b.ParseJob(in, Today(clock))
	if err != nil {
		t.Fatalf("ParseJob(%+v): %v", in, err)
	}
	e, _, err := b.RecordJob(j, 0, "", clock)
	if err != nil {
		t.Fatalf("RecordJob: %v", err)
	}
	return e
}

func setup(t *testing.T) *Book {
	b := New()
	if _, err := b.AddTechnician("Asha Rao", clock); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AddTechnician("Ben Cruz", clock); err != nil {
		t.Fatal(err)
	}
	mustRules(t, b, baseRules("2026-01-01", map[string]string{"T1": "12,000", "T2": ""}))
	return b
}

func slip(t *testing.T, b *Book, tech, month string) Slip {
	t.Helper()
	s, err := b.Slip(tech, month)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The worked example from the docs page, by hand:
//
//	base                                   12,000.00
//	J-1 Installation 400 + 14.5 km slab 60 +  parts 5% of 1,250 = 62.50
//	J-2 Repair 250 + 32.0 km = 150 + 2.0 km x 8 = 166 + AMC 10% of 3,000 = 300
//	J-3 no-show                              -300
//	callback on J-1 within 7 days           -200
//	earnings 12,000 + 400 + 60 + 62.50 + 250 + 166 + 300 = 13,238.50
//	penalties 500, net 12,738.50
func TestWorkedExample(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "J-1", Tech: "T1", Type: "installation", Closed: "2026-11-03", Km: "14.5", Parts: "1,250"})
	mustJob(t, b, JobInput{ID: "J-2", Tech: "T1", Type: "Repair", Closed: "2026-11-10", Km: "32", AMC: "3000"})
	mustJob(t, b, JobInput{ID: "J-3", Tech: "T1", Type: "Repair", Closed: "2026-11-11", NoShow: true})
	if _, _, err := b.RecordCallback(CallbackInput{JobID: "j1", Date: "2026-11-08"}, clock); err != nil {
		t.Fatal(err)
	}
	s := slip(t, b, "T1", "2026-11")
	if s.Incomplete() {
		t.Fatalf("problems: %v", s.Problems)
	}
	if s.Earnings != 1323850 || s.Penalties != 50000 || s.Net != 1273850 {
		t.Fatalf("earnings %s penalties %s net %s", s.Earnings, s.Penalties, s.Net)
	}
	var sum Paise
	for _, l := range s.Lines {
		sum += l.Amount
		if l.How == "" || l.Rules == 0 {
			t.Errorf("line %+v does not say how it was worked out or under which rules", l)
		}
	}
	if sum != s.Net {
		t.Fatalf("the lines add to %s but the slip says %s", sum, s.Net)
	}
	if s.Jobs != 3 || s.NoShows != 1 || s.Callbacks != 1 {
		t.Fatalf("counts %d %d %d", s.Jobs, s.NoShows, s.Callbacks)
	}
}

// Hazard 1: a rule change must not reprice jobs closed before it took effect,
// and must not change base pay for earlier months.
func TestRuleChangeDoesNotRewritePastMonths(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "A1", Tech: "T1", Type: "Repair", Closed: "2026-11-30", Km: "3"})
	mustJob(t, b, JobInput{ID: "A2", Tech: "T1", Type: "Repair", Closed: "2026-12-01", Km: "3"})
	nov := slip(t, b, "T1", "2026-11")
	newer := baseRules("2026-12-01", map[string]string{"T1": "15000"})
	newer.Rates = []struct{ Type, Pay string }{{"Repair", "300"}, {"Installation", "450"}}
	mustRules(t, b, newer)
	if again := slip(t, b, "T1", "2026-11"); again.Net != nov.Net {
		t.Fatalf("November changed from %s to %s after December's rules were added", nov.Net, again.Net)
	}
	dec := slip(t, b, "T1", "2026-12")
	if dec.Net != 1500000+30000 {
		t.Fatalf("December net %s", dec.Net)
	}
	for _, l := range dec.Lines {
		if l.Rules != 2 {
			t.Errorf("December line under rules v%d: %+v", l.Rules, l)
		}
	}
}

// Hazard 1, part two: a rule change that would alter an issued slip is held
// back until confirmed, and names the slip.
func TestRuleChangeAffectingIssuedSlipNeedsConfirm(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "A1", Tech: "T1", Type: "Repair", Closed: "2026-11-12"})
	if _, err := b.Issue("T1", "2026-11", clock); err != nil {
		t.Fatal(err)
	}
	r, err := b.ParseRules(baseRules("2026-11-10", map[string]string{"T1": "12000"}))
	if err != nil {
		t.Fatal(err)
	}
	r.Rates[1].Pay = 99900
	_, changed, err := b.AddRules(r, false, clock)
	if !errors.Is(err, ErrWouldChangeIssued) || len(changed) != 1 || changed[0].Month != "2026-11" {
		t.Fatalf("err %v changed %+v", err, changed)
	}
	if len(b.Rules) != 1 {
		t.Fatal("refused rules were kept")
	}
	if _, _, err := b.AddRules(r, true, clock); err != nil {
		t.Fatal(err)
	}
	c, _ := b.Compare("T1", "2026-11")
	if !c.Changed || c.Delta != 99900-25000 {
		t.Fatalf("issued slip shows changed=%v delta=%s", c.Changed, c.Delta)
	}
}

// Hazard 2: slab boundaries are inclusive at the top and the slab is named.
func TestDistanceSlabBoundaries(t *testing.T) {
	b := setup(t)
	r := b.RuleFor("2026-11-01")
	cases := []struct {
		km   Tenths
		want Paise
	}{
		{0, 0}, {50, 0}, {51, 6000}, {150, 6000}, {151, 15000}, {300, 15000},
		{301, 15000 + 80}, // 0.1 km past the top at 8.00/km
		{325, 15000 + 2000},
	}
	for _, c := range cases {
		got, how := r.DistancePay(c.km)
		if got != c.want {
			t.Errorf("%s pays %s, want %s (%s)", c.km, got, c.want, how)
		}
		if !strings.Contains(how, c.km.String()) {
			t.Errorf("how %q does not repeat the distance", how)
		}
	}
	if _, how := r.DistancePay(150); !strings.Contains(how, "up to 15.0 km (inclusive)") {
		t.Errorf("boundary not stated: %q", how)
	}
}

// Hazard 3: the same job typed two ways is refused, not paid twice; two
// spellings of one technician are refused.
func TestLookalikeDuplicatesRefused(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "J-101", Tech: "T1", Type: "Repair", Closed: "2026-11-03"})
	j, err := b.ParseJob(JobInput{ID: "j 101", Tech: "T2", Type: "Repair", Closed: "2026-11-04"}, Today(clock))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.RecordJob(j, 0, "", clock); err == nil || !strings.Contains(err.Error(), "J-101") {
		t.Fatalf("a look-alike job number was accepted: %v", err)
	}
	if _, err := b.AddTechnician("asha  RAO.", clock); err == nil {
		t.Fatal("a look-alike technician was accepted")
	}
	if _, err := b.ParseRules(RulesInput{EffectiveFrom: "2026-12-01", Rates: []struct{ Type, Pay string }{{"AC Repair", "1"}, {"ac-repair", "2"}}}); err == nil {
		t.Fatal("look-alike job types in one rule set were accepted")
	}
	// A job type typed differently from the rule still matches it.
	mustJob(t, b, JobInput{ID: "J-102", Tech: "T1", Type: "REPAIR ", Closed: "2026-11-05"})
	if s := slip(t, b, "T1", "2026-11"); s.Incomplete() {
		t.Fatalf("problems: %v", s.Problems)
	}
}

// Hazard 4: callbacks land on the original technician, in the callback's
// month, once per job, and only inside the window.
func TestCallbackAttribution(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "C1", Tech: "T1", Type: "Repair", Closed: "2026-10-28"})
	mustJob(t, b, JobInput{ID: "C2", Tech: "T1", Type: "Repair", Closed: "2026-11-01"})
	for _, c := range []CallbackInput{
		{JobID: "C1", Date: "2026-11-04"}, // 7 days, the window edge: inside, charged in November
		{JobID: "C1", Date: "2026-11-02"}, // 5 days: earlier, so this one is charged and 11-04 is not
		{JobID: "C2", Date: "2026-11-09"}, // 8 days: outside
	} {
		if _, _, err := b.RecordCallback(c, clock); err != nil {
			t.Fatal(err)
		}
	}
	if s := slip(t, b, "T2", "2026-11"); s.Penalties != 0 {
		t.Fatal("another technician was charged")
	}
	oct := slip(t, b, "T1", "2026-10")
	if oct.Penalties != 0 {
		t.Fatalf("October charged %s for a November callback", oct.Penalties)
	}
	nov := slip(t, b, "T1", "2026-11")
	if nov.Penalties != 20000 || nov.Callbacks != 3 {
		t.Fatalf("November penalties %s callbacks %d", nov.Penalties, nov.Callbacks)
	}
	notes := strings.Join(nov.Notes, "\n")
	if !strings.Contains(notes, "already penalised") || !strings.Contains(notes, "outside the 7-day window") {
		t.Fatalf("the uncharged callbacks are not explained: %s", notes)
	}
	if _, _, err := b.RecordCallback(CallbackInput{JobID: "C2", Date: "2026-10-30"}, clock); err == nil {
		t.Fatal("a callback before the job closed was accepted")
	}
	if _, _, err := b.RecordCallback(CallbackInput{JobID: "nope", Date: "2026-11-30"}, clock); err == nil {
		t.Fatal("a callback on an unknown job was accepted")
	}
}

// Hazard 5: a job that cannot be priced makes the slip incomplete and it
// cannot be issued; it never counts as zero.
func TestUnpricedJobBlocksTheSlip(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "U1", Tech: "T1", Type: "Gas refill", Closed: "2026-11-03"})
	s := slip(t, b, "T1", "2026-11")
	if !s.Incomplete() || !strings.Contains(s.Problems[0], "Gas refill") {
		t.Fatalf("an unpriced job type is not reported: %+v", s.Problems)
	}
	if _, err := b.Issue("T1", "2026-11", clock); err == nil {
		t.Fatal("an incomplete slip was issued")
	}
	mustJob(t, b, JobInput{ID: "U2", Tech: "T2", Type: "Repair", Closed: "2025-06-01"})
	if s := slip(t, b, "T2", "2025-06"); len(s.Problems) != 2 {
		t.Fatalf("a job before any rules: problems %v", s.Problems)
	}
}

// Rules recorded before a technician joined give them no base pay, said aloud.
func TestMissingBaseIsNoted(t *testing.T) {
	b := setup(t)
	if _, err := b.AddTechnician("Carlo Reyes", clock); err != nil {
		t.Fatal(err)
	}
	s := slip(t, b, "T3", "2026-11")
	if s.Net != 0 || len(s.Notes) == 0 || !strings.Contains(s.Notes[0], "no base pay") {
		t.Fatalf("%+v", s)
	}
}

// Hazard 6: corrections give the same totals whatever order the log holds
// them in, and a correction is a new entry that leaves the original visible.
func TestCorrectionsAreOrderIndependent(t *testing.T) {
	b := setup(t)
	e := mustJob(t, b, JobInput{ID: "K1", Tech: "T1", Type: "Repair", Closed: "2026-11-03", Km: "10"})
	mustJob(t, b, JobInput{ID: "K2", Tech: "T1", Type: "Installation", Closed: "2026-11-04"})
	k3 := mustJob(t, b, JobInput{ID: "K3", Tech: "T1", Type: "Repair", Closed: "2026-11-05"})
	fixed, _ := b.ParseJob(JobInput{ID: "K1", Tech: "T1", Type: "Repair", Closed: "2026-11-03", Km: "20"}, Today(clock))
	if _, _, err := b.RecordJob(fixed, e.Seq, "km misread from the log book", clock); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.RecordJob(fixed, e.Seq, "again", clock); err == nil {
		t.Fatal("a superseded entry was corrected a second time")
	}
	if _, _, err := b.Void(k3.Seq, "duplicate ticket", clock); err != nil {
		t.Fatal(err)
	}
	want := slip(t, b, "T1", "2026-11")
	if want.Net != 1200000+25000+15000+40000 {
		t.Fatalf("net %s", want.Net)
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 20; i++ {
		c := b.clone()
		rng.Shuffle(len(c.Entries), func(x, y int) { c.Entries[x], c.Entries[y] = c.Entries[y], c.Entries[x] })
		if got := slip(t, c, "T1", "2026-11"); !sameSlip(got, want) {
			t.Fatalf("shuffled log gives %s, in order %s", got.Net, want.Net)
		}
	}
	if len(b.Entries) != 5 || b.Statuses()[e.Seq].State != "superseded" {
		t.Fatal("the original entry is not kept and marked")
	}
}

// Hazard 6: a job recorded after a slip was issued shows as a change, with
// the amount, and the save reports the slip it made out of date.
func TestLateJobFlagsIssuedSlip(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "L1", Tech: "T1", Type: "Repair", Closed: "2026-11-03"})
	first, err := b.Issue("T1", "2026-11", clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Issue("T1", "2026-11", clock); err == nil {
		t.Fatal("an unchanged slip was issued twice")
	}
	j, _ := b.ParseJob(JobInput{ID: "L2", Tech: "T1", Type: "Installation", Closed: "2026-11-29"}, Today(clock))
	_, changed, err := b.RecordJob(j, 0, "", clock)
	if err != nil || len(changed) != 1 || changed[0].No != first.No {
		t.Fatalf("late job did not report the slip it changed: %v %+v", err, changed)
	}
	c, _ := b.Compare("T1", "2026-11")
	if !c.Changed || c.Delta != 40000 {
		t.Fatalf("changed=%v delta=%s", c.Changed, c.Delta)
	}
	second, err := b.Issue("T1", "2026-11", clock)
	if err != nil || second.Replaces != first.No {
		t.Fatalf("revised slip %+v %v", second, err)
	}
	// The frozen copy survives a save and reload unchanged.
	raw, _ := json.Marshal(b)
	var back Book
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if c, _ := back.Compare("T1", "2026-11"); c.Changed {
		t.Fatal("a reloaded issued slip reads as changed")
	}
}

// Penalties above the warning share, and a negative net, are flagged.
func TestPenaltyWarnings(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "N1", Tech: "T2", Type: "Repair", Closed: "2026-11-03", NoShow: true})
	s := slip(t, b, "T2", "2026-11")
	if !s.OverWarn || !s.Negative || s.Net != -30000 {
		t.Fatalf("%+v", s)
	}
	mustJob(t, b, JobInput{ID: "N2", Tech: "T2", Type: "Installation", Closed: "2026-11-04"})
	mustJob(t, b, JobInput{ID: "N3", Tech: "T2", Type: "Repair", Closed: "2026-11-05"})
	// earnings 650, penalties 300: 46%, over the 3% default (Code on Wages s.19(4) fines cap).
	if New().Settings.WarnPenaltyBP != 300 {
		t.Fatalf("default warning %s, want 3%%", New().Settings.WarnPenaltyBP)
	}
	if s := slip(t, b, "T2", "2026-11"); !s.OverWarn || s.Negative {
		t.Fatalf("46%% not flagged at the 3%% default: %+v", s)
	}
	b.Settings.WarnPenaltyBP = 5000
	if s := slip(t, b, "T2", "2026-11"); s.OverWarn || s.Negative {
		t.Fatalf("%+v", s)
	}
	b.Settings.WarnPenaltyBP = 4600 // 300/650 = 46.15%, over 46.00%
	if s := slip(t, b, "T2", "2026-11"); !s.OverWarn {
		t.Fatal("not flagged just over the threshold")
	}
}

func TestJobValidation(t *testing.T) {
	b := setup(t)
	today := Today(clock)
	bad := []JobInput{
		{ID: "", Tech: "T1", Type: "Repair", Closed: "2026-11-01"},
		{ID: "X", Tech: "T9", Type: "Repair", Closed: "2026-11-01"},
		{ID: "X", Tech: "T1", Type: "", Closed: "2026-11-01"},
		{ID: "X", Tech: "T1", Type: "Repair", Closed: "2026-12-21"}, // tomorrow
		{ID: "X", Tech: "T1", Type: "Repair", Closed: "01/11/2026"},
		{ID: "X", Tech: "T1", Type: "Repair", Closed: "2026-11-01", Km: "1,5"},
		{ID: "X", Tech: "T1", Type: "Repair", Closed: "2026-11-01", NoShow: true, Km: "4"},
	}
	for _, in := range bad {
		if _, err := b.ParseJob(in, today); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	if _, _, err := b.Void(99, "x", clock); err == nil {
		t.Fatal("voided a missing entry")
	}
	e := mustJob(t, b, JobInput{ID: "V1", Tech: "T1", Type: "Repair", Closed: "2026-11-01"})
	if _, _, err := b.Void(e.Seq, " ", clock); err == nil {
		t.Fatal("voided without a reason")
	}
}

func TestSettingsAndRulesValidation(t *testing.T) {
	b := setup(t)
	if err := b.SetSettings(Settings{Currency: "PHP", WarnPenaltyBP: 5000}); err == nil {
		t.Fatal("currency changed after rules were recorded")
	}
	in := baseRules("2026-12-01", nil)
	in.Slabs = []struct{ UpTo, Pay string }{{"5", "0"}, {"5.0", "10"}}
	if _, err := b.ParseRules(in); err == nil {
		t.Fatal("two slabs ending at the same km accepted")
	}
	in = baseRules("2026-12-01", map[string]string{"T7": "1"})
	if _, err := b.ParseRules(in); err == nil {
		t.Fatal("base pay for an unknown technician accepted")
	}
	in = baseRules("2026-12-01", nil)
	in.PartsPct = "1,5"
	if _, err := b.ParseRules(in); err == nil {
		t.Fatal("a decimal comma in a percentage was accepted")
	}
	// Same effective date: the later version governs.
	again := baseRules("2026-01-01", map[string]string{"T1": "13000"})
	mustRules(t, b, again)
	if r := b.RuleFor("2026-05-01"); r.Version != 2 {
		t.Fatalf("rule v%d governs", r.Version)
	}
}

func TestOverviewReportsOrphanCallbacks(t *testing.T) {
	b := setup(t)
	e := mustJob(t, b, JobInput{ID: "O1", Tech: "T1", Type: "Repair", Closed: "2026-11-01"})
	if _, _, err := b.RecordCallback(CallbackInput{JobID: "O1", Date: "2026-11-02"}, clock); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Void(e.Seq, "wrong ticket", clock); err != nil {
		t.Fatal(err)
	}
	o, err := b.Month("2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Problems) != 1 || len(o.Rows) != 2 {
		t.Fatalf("%+v", o)
	}
	if o.TotalNet != 1200000 {
		t.Fatalf("total %s", o.TotalNet)
	}
}

// The callback window is inclusive: a callback exactly window days after the
// job closed is penalised, one day later is not.
func TestCallbackWindowEdge(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "E1", Tech: "T2", Type: "Repair", Closed: "2026-11-10"})
	mustJob(t, b, JobInput{ID: "E2", Tech: "T2", Type: "Repair", Closed: "2026-11-10"})
	for _, c := range []CallbackInput{{JobID: "E1", Date: "2026-11-17"}, {JobID: "E2", Date: "2026-11-18"}} {
		if _, _, err := b.RecordCallback(c, clock); err != nil {
			t.Fatal(err)
		}
	}
	if s := slip(t, b, "T2", "2026-11"); s.Penalties != 20000 {
		t.Fatalf("penalties %s", s.Penalties)
	}
}

// A callback on a no-show job is not a second penalty: there was no work to come back to.
func TestCallbackOnNoShowIsNotPenalisedTwice(t *testing.T) {
	b := setup(t)
	mustJob(t, b, JobInput{ID: "NS1", Tech: "T2", Type: "Repair", Closed: "2026-11-10", NoShow: true})
	if _, _, err := b.RecordCallback(CallbackInput{JobID: "NS1", Date: "2026-11-11", Note: "nobody came"}, clock); err != nil {
		t.Fatal(err)
	}
	s := slip(t, b, "T2", "2026-11")
	if s.Penalties != 30000 || len(s.Notes) == 0 || !strings.Contains(strings.Join(s.Notes, " "), "no-show") {
		t.Fatalf("penalties %s, notes %v: want only the 300.00 no-show penalty and a note", s.Penalties, s.Notes)
	}
}

// A job corrected to close after its callback must not charge "-5 days after" as a penalty.
func TestCallbackBeforeCorrectedCloseDateIsAProblem(t *testing.T) {
	b := setup(t)
	e := mustJob(t, b, JobInput{ID: "C1", Tech: "T2", Type: "Repair", Closed: "2026-11-02"})
	if _, _, err := b.RecordCallback(CallbackInput{JobID: "C1", Date: "2026-11-05"}, clock); err != nil {
		t.Fatal(err)
	}
	j, err := b.ParseJob(JobInput{ID: "C1", Tech: "T2", Type: "Repair", Closed: "2026-11-10"}, Today(clock))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.RecordJob(j, e.Seq, "actually closed on the 10th", clock); err != nil {
		t.Fatal(err)
	}
	s := slip(t, b, "T2", "2026-11")
	if s.Penalties != 0 || !s.Incomplete() {
		t.Fatalf("penalties %s, problems %v: want no penalty and the slip held as incomplete", s.Penalties, s.Problems)
	}
	if _, err := b.Issue("T2", "2026-11", clock); err == nil {
		t.Fatal("issued a slip with a callback dated before its job")
	}
}

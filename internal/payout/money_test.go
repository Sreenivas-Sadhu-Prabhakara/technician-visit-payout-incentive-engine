package payout

import (
	"strings"
	"testing"
)

func TestParseMoneyAcceptsBothGroupings(t *testing.T) {
	cases := map[string]Paise{
		"0":            0,
		"1250":         125000,
		"1250.5":       125050,
		"1,250.50":     125050,
		"1,00,000":     10000000,
		"100,000":      10000000,
		"12,34,567.89": 123456789,
		"1,234,567.89": 123456789,
		"₹ 450":        45000,
		"₱80.25":       8025,
		".5":           50,
	}
	for in, want := range cases {
		got, err := ParseMoney(in, "amount")
		if err != nil || got != want {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}

// Trap 25: a comma that is not a thousands separator must be refused, never
// stripped. "1,5" is not 15, "1,00,00" is not 10,000, "80,50" is not 8,050.
func TestParseMoneyRefusesMisplacedCommas(t *testing.T) {
	for _, in := range []string{"1,5", "1,00,00", "80,50", "1,2345", ",100", "100,", "1,,000", "1,000,00"} {
		_, err := ParseMoney(in, "parts sold")
		if err == nil {
			t.Errorf("ParseMoney(%q) accepted a misplaced comma", in)
			continue
		}
		if !strings.Contains(err.Error(), in) {
			t.Errorf("the error for %q does not quote what was typed: %v", in, err)
		}
	}
}

func TestParseMoneyRefusesOtherNonsense(t *testing.T) {
	for _, in := range []string{"", "  ", "-5", "12.345", "1.2.3", "abc", "12a", "1e3"} {
		if _, err := ParseMoney(in, "amount"); err == nil {
			t.Errorf("ParseMoney(%q) was accepted", in)
		}
	}
}

func TestParseKmAndPercent(t *testing.T) {
	if d, err := ParseKm("14.5", "km"); err != nil || d != 145 {
		t.Fatalf("14.5 km = %d, %v", d, err)
	}
	if _, err := ParseKm("14.55", "km"); err == nil {
		t.Fatal("two decimal places of a km should be refused, not rounded away")
	}
	if p, err := ParsePercent("2.5%", "pct"); err != nil || p != 250 {
		t.Fatalf("2.5%% = %d, %v", p, err)
	}
	if _, err := ParsePercent("100.01", "pct"); err == nil {
		t.Fatal("more than 100% accepted")
	}
}

func TestApplyBPRoundsHalfUp(t *testing.T) {
	cases := []struct {
		base Paise
		rate BP
		want Paise
	}{
		{125000, 250, 3125}, // 2.5% of 1,250.00 = 31.25
		{40, 200, 1},        // 2% of 0.40 = 0.8 paisa -> 1, never rounded to nothing
		{25, 200, 1},        // 0.5 paisa -> 1 (half up)
		{24, 200, 0},        // 0.48 paisa -> 0
		{99999, 10000, 99999},
	}
	for _, c := range cases {
		if got := ApplyBP(c.base, c.rate); got != c.want {
			t.Errorf("ApplyBP(%d, %d) = %d, want %d", c.base, c.rate, got, c.want)
		}
	}
	if got := PerKm(1250, 35); got != 4375 { // 3.5 km at 12.50/km = 43.75
		t.Errorf("PerKm = %d", got)
	}
	if got := PerKm(333, 1); got != 33 { // 0.1 km at 3.33 = 0.333 -> 0.33
		t.Errorf("PerKm small = %d", got)
	}
}

func TestMoneyString(t *testing.T) {
	for p, want := range map[Paise]string{0: "0.00", 5: "0.05", 123456789: "12,34,567.89", -150: "-1.50", 100000: "1,000.00"} {
		if got := p.String(); got != want {
			t.Errorf("%d -> %q, want %q", p, got, want)
		}
	}
}

func TestKeyMatchesLookalikes(t *testing.T) {
	if Key("J-101") != Key("j 101") || Key("J101") != Key("j.101") {
		t.Fatal("job number look-alikes do not match")
	}
	if Key("Asha Rao") != Key("asha.rao") {
		t.Fatal("name look-alikes do not match")
	}
	if Key("J-101") == Key("J-1010") {
		t.Fatal("different jobs matched")
	}
}

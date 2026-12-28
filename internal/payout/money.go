// Package payout works out what a field technician has earned in a month from
// the jobs they closed, under the pay rules the firm had in force when each job
// was done, and lays it out as a slip the technician can check line by line.
//
// Every function here is pure: nothing touches the network, the clock or the
// filesystem. Money is whole paise (or centavos) in an int64, distance is
// tenths of a kilometre, and percentages are basis points, so no binary
// floating point ever enters a sum.
package payout

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Paise is an amount of money in the smallest unit: paise for rupees,
// centavos for pesos. 100 = 1.00.
type Paise int64

// Tenths is a distance in tenths of a kilometre. 145 = 14.5 km.
type Tenths int64

// BP is a percentage in basis points. 250 = 2.50%.
type BP int64

// A comma is accepted only as a well-formed thousands separator, in Indian
// (1,00,000) or international (100,000) grouping. Anything else — "1,5",
// "1,00,00", "80,50" — is refused rather than read as some other number.
var (
	indianGroups = regexp.MustCompile(`^[0-9]{1,2}(,[0-9]{2})*,[0-9]{3}$`)
	intlGroups   = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)
	plainDigits  = regexp.MustCompile(`^[0-9]+$`)
)

// parseFixed reads a non-negative decimal with at most places decimal places
// and returns it scaled by 10^places. what names the field in error messages.
func parseFixed(raw, what string, places int) (int64, error) {
	t := strings.TrimSpace(raw)
	for _, sym := range []string{"₹", "₱", "Rs.", "Rs", "PHP", "INR"} {
		if strings.HasPrefix(t, sym) {
			t = strings.TrimSpace(t[len(sym):])
			break
		}
	}
	t = strings.TrimSuffix(strings.TrimSpace(t), "%")
	t = strings.TrimSpace(t)
	if t == "" {
		return 0, fmt.Errorf("%s is blank: type 0 if it is nothing", what)
	}
	if strings.HasPrefix(t, "-") {
		return 0, fmt.Errorf("%s %q is negative: this field takes zero or more", what, raw)
	}
	whole, frac := t, ""
	if i := strings.IndexByte(t, '.'); i >= 0 {
		whole, frac = t[:i], t[i+1:]
	}
	if whole == "" {
		whole = "0"
	}
	if strings.ContainsRune(whole, ',') {
		if !indianGroups.MatchString(whole) && !intlGroups.MatchString(whole) {
			return 0, fmt.Errorf("%s %q has a comma that is not a thousands separator: write 1,00,000 or 100,000, and use a full stop for decimals", what, raw)
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	if !plainDigits.MatchString(whole) || (frac != "" && !plainDigits.MatchString(frac)) {
		return 0, fmt.Errorf("%s %q is not a number", what, raw)
	}
	if len(frac) > places {
		return 0, fmt.Errorf("%s %q has more than %d decimal places", what, raw, places)
	}
	if len(whole) > 13 {
		return 0, fmt.Errorf("%s %q is too large", what, raw)
	}
	var n int64
	for _, c := range whole {
		n = n*10 + int64(c-'0')
	}
	for i := 0; i < places; i++ {
		n *= 10
		if i < len(frac) {
			n += int64(frac[i] - '0')
		}
	}
	return n, nil
}

// ParseMoney reads an amount like "1,250.50", "1,00,000" or "₹ 450" into
// paise. Two decimal places at most; negatives are refused.
func ParseMoney(raw, what string) (Paise, error) {
	n, err := parseFixed(raw, what, 2)
	return Paise(n), err
}

// ParseKm reads a distance like "14.5" into tenths of a kilometre.
func ParseKm(raw, what string) (Tenths, error) {
	n, err := parseFixed(raw, what, 1)
	return Tenths(n), err
}

// ParsePercent reads "2.5" or "2.5%" into basis points, refusing more than 100%.
func ParsePercent(raw, what string) (BP, error) {
	n, err := parseFixed(raw, what, 2)
	if err != nil {
		return 0, err
	}
	if n > 10000 {
		return 0, fmt.Errorf("%s %q is more than 100%%", what, raw)
	}
	return BP(n), nil
}

// ApplyBP is rate applied to base, rounded half up to the paisa. It is the
// only place a percentage meets money. Both arguments are non-negative here.
func ApplyBP(base Paise, rate BP) Paise {
	return Paise((int64(base)*int64(rate) + 5000) / 10000)
}

// PerKm is perKm (paise per whole km) times a distance in tenths, half up.
func PerKm(perKm Paise, d Tenths) Paise {
	return Paise((int64(perKm)*int64(d) + 5) / 10)
}

// String renders paise with Indian-style grouping, e.g. "1,23,456.78". The
// same grouping is used for pesos: it is a display choice, not a parse rule.
func (p Paise) String() string {
	neg := p < 0
	if neg {
		p = -p
	}
	digits := fmt.Sprintf("%d", int64(p)/100)
	if len(digits) > 3 {
		head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
		var parts []string
		for len(head) > 2 {
			parts = append([]string{head[len(head)-2:]}, parts...)
			head = head[:len(head)-2]
		}
		if head != "" {
			parts = append([]string{head}, parts...)
		}
		digits = strings.Join(parts, ",") + "," + tail
	}
	s := fmt.Sprintf("%s.%02d", digits, int64(p)%100)
	if neg {
		return "-" + s
	}
	return s
}

// String renders a distance as "14.5 km".
func (t Tenths) String() string { return fmt.Sprintf("%d.%d km", int64(t)/10, int64(t)%10) }

// String renders basis points as "2.50%".
func (b BP) String() string { return fmt.Sprintf("%d.%02d%%", int64(b)/100, int64(b)%100) }

// Key normalises a name or an identifier for matching: case, spaces and
// punctuation removed, so "J-101", "j 101" and "J101" are the same job and
// "Asha Rao" and "asha.rao" the same person.
func Key(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

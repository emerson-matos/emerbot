package domain

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Money is an amount in centavos. It is an integer in memory and in DynamoDB,
// and a decimal number of reais in JSON — its encoding is the only place the
// two units meet on the HTTP edge (ADR-032).
//
// DynamoDB is unaffected by the JSON methods: attributevalue has its own
// marshaler interface and writes the underlying integer.
type Money int64

// errMoneyFormat is what a JSON amount that is not a plain decimal gets.
var errMoneyFormat = errors.New("amount must be a number in reais with at most two decimal places")

// MoneyFromReais rounds a float amount in reais to the nearest centavo, half
// away from zero. It is for the edges that can only offer a float — the LLM
// tool arguments. The HTTP edge never goes through a float.
func MoneyFromReais(reais float64) Money {
	return Money(math.Round(reais * 100))
}

// Reais is the amount as a float, for the payloads the model reads. Never do
// arithmetic on the result.
func (m Money) Reais() float64 { return float64(m) / 100 }

// Abs drops the sign.
func (m Money) Abs() Money {
	if m < 0 {
		return -m
	}
	return m
}

// split returns the sign and the whole and fractional digits. The magnitude is
// unsigned so the most negative int64 does not overflow when negated.
func (m Money) split() (sign string, reais, centavos uint64) {
	magnitude := uint64(m)
	if m < 0 {
		sign, magnitude = "-", -magnitude
	}
	return sign, magnitude / 100, magnitude % 100
}

// BRL renders the amount as Brazilian currency: "R$ 1.234,56", "-R$ 0,05".
func (m Money) BRL() string {
	sign, reais, centavos := m.split()
	digits := strconv.FormatUint(reais, 10)
	var b strings.Builder
	b.WriteString(sign)
	b.WriteString("R$ ")
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(d)
	}
	fmt.Fprintf(&b, ",%02d", centavos)
	return b.String()
}

// MarshalJSON writes reais with exactly two decimals: 123456 is 1234.56.
func (m Money) MarshalJSON() ([]byte, error) {
	sign, reais, centavos := m.split()
	return fmt.Appendf(nil, "%s%d.%02d", sign, reais, centavos), nil
}

// UnmarshalJSON reads the number's own digits, so no float rounding can move a
// centavo. More than two decimals is an error rather than a rounding: an amount
// that precise was computed wrong by whoever sent it. As usual, null leaves the
// value alone.
func (m *Money) UnmarshalJSON(data []byte) error {
	s := string(data)
	if s == "null" {
		return nil
	}
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > 2 {
		return errMoneyFormat
	}
	// The JSON decoder has already vetted the number's grammar, so gluing the
	// digits together is the amount in centavos. ParseInt still refuses quotes,
	// exponents and overflow.
	centavos, err := strconv.ParseInt(whole+(frac + "00")[:2], 10, 64)
	if err != nil {
		return errMoneyFormat
	}
	*m = Money(centavos)
	return nil
}

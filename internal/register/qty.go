// Package register implements an append-only, hash-chained controlled-drugs
// register: receipts in, issues out, and every running balance derived by
// replaying the chain rather than read from a stored total.
//
// Nothing in this package knows anything about any drug schedule. The drug list
// is whatever the user put in it.
package register

import (
	"errors"
	"fmt"
	"strings"
)

// Scale is the number of sub-units a Qty holds per whole unit of the drug's own
// unit of count: three decimal places. Enough for 0.5 mL of an injection and
// 0.25 of a scored tablet, and exact for every whole tablet, capsule, patch,
// ampoule or vial there will ever be.
const Scale = 1000

// DecimalPlaces is Scale written as a count of digits after the point.
const DecimalPlaces = 3

// Qty is an exact quantity of a controlled drug, held as a whole number of
// thousandths of that drug's own unit.
//
// It is an integer and it is never a float. A quantity in this register is the
// thing that turns a clerical slip into a criminal matter, so it is not stored,
// parsed, added or printed through a binary floating-point value at any point:
// 0.1 + 0.2 is exactly 0.3 here, and a balance of 0 is exactly 0 rather than
// something within a whisker of it.
type Qty int64

// ErrNotAQuantity is returned for anything that is not a plain decimal number.
var ErrNotAQuantity = errors.New("not a quantity")

// ParseQty reads a decimal quantity from text. It accepts a whole number or a
// decimal with up to three places, with an optional leading sign, and refuses
// everything else — including anything in exponent form, which is how a
// spreadsheet quietly tells you it has already lost your digits.
func ParseQty(text string) (Qty, error) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return 0, fmt.Errorf("a quantity is required: %w", ErrNotAQuantity)
	}
	// A quantity typed by a person may carry thousands separators or the unit
	// itself; strip the separators, refuse the rest below.
	raw = strings.ReplaceAll(raw, ",", "")
	raw = strings.ReplaceAll(raw, " ", "")

	negative := false
	switch raw[0] {
	case '-':
		negative, raw = true, raw[1:]
	case '+':
		raw = raw[1:]
	}
	if raw == "" {
		return 0, fmt.Errorf("%q is not a quantity: %w", text, ErrNotAQuantity)
	}

	whole, fraction, hasPoint := strings.Cut(raw, ".")
	if hasPoint && whole == "" && fraction == "" {
		return 0, fmt.Errorf("%q is not a quantity: %w", text, ErrNotAQuantity)
	}
	if strings.ContainsAny(raw, "eE") {
		return 0, fmt.Errorf("%q is in exponent form, which has already lost digits: type the quantity out in full: %w", text, ErrNotAQuantity)
	}
	if len(fraction) > DecimalPlaces {
		return 0, fmt.Errorf("%q has more than %d decimal places; this register counts to thousandths of a unit: %w", text, DecimalPlaces, ErrNotAQuantity)
	}

	var units int64
	for _, digit := range whole {
		if digit < '0' || digit > '9' {
			return 0, fmt.Errorf("%q is not a quantity: %w", text, ErrNotAQuantity)
		}
		if units > (1<<62)/10 {
			return 0, fmt.Errorf("%q is larger than this register will hold: %w", text, ErrNotAQuantity)
		}
		units = units*10 + int64(digit-'0')
	}

	thousandths := int64(0)
	padded := fraction + strings.Repeat("0", DecimalPlaces-len(fraction))
	for _, digit := range padded {
		if digit < '0' || digit > '9' {
			return 0, fmt.Errorf("%q is not a quantity: %w", text, ErrNotAQuantity)
		}
		thousandths = thousandths*10 + int64(digit-'0')
	}

	if units > (1<<62)/Scale {
		return 0, fmt.Errorf("%q is larger than this register will hold: %w", text, ErrNotAQuantity)
	}
	total := units*Scale + thousandths
	if negative {
		total = -total
	}
	return Qty(total), nil
}

// MustParseQty is ParseQty for a literal written in this package's own tests
// and defaults. It panics on bad input, which is a programming error.
func MustParseQty(text string) Qty {
	q, err := ParseQty(text)
	if err != nil {
		panic(err)
	}
	return q
}

// Canonical writes the quantity with exactly three decimal places. This is the
// form that goes into the hash, so it must not vary with how the number was
// typed: "2", "2.0" and "2.000" all hash as the same quantity because they are
// the same quantity.
func (q Qty) Canonical() string {
	sign := ""
	n := int64(q)
	if n < 0 {
		sign, n = "-", -n
	}
	return fmt.Sprintf("%s%d.%03d", sign, n/Scale, n%Scale)
}

// String writes the quantity the short way for a person to read: whole numbers
// without a decimal point, fractions without trailing noughts.
func (q Qty) String() string {
	out := q.Canonical()
	if strings.Contains(out, ".") {
		out = strings.TrimRight(out, "0")
		out = strings.TrimSuffix(out, ".")
	}
	if out == "" || out == "-" {
		return "0"
	}
	return out
}

// MarshalJSON writes a quantity as a JSON string, never as a JSON number.
//
// A JSON number is read back by most parsers — including a browser's — as a
// 64-bit float, and that is the one place a quantity could lose a digit between
// this tool and the interface it serves. A string cannot.
func (q Qty) MarshalJSON() ([]byte, error) {
	return []byte(`"` + q.String() + `"`), nil
}

// UnmarshalJSON reads a quantity from either a JSON string or a bare JSON
// number, parsing the digits as text in both cases. A bare number is accepted
// because a hand-edited data file or a script will write one; it is never
// routed through a float on the way in.
func (q *Qty) UnmarshalJSON(raw []byte) error {
	text := strings.TrimSpace(string(raw))
	if text == "null" {
		*q = 0
		return nil
	}
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text = text[1 : len(text)-1]
	}
	parsed, err := ParseQty(text)
	if err != nil {
		return err
	}
	*q = parsed
	return nil
}

// Positive reports whether the quantity is a real movement: a receipt or an
// issue of nought is not an entry, it is a mistake.
func (q Qty) Positive() bool { return q > 0 }

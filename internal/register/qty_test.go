package register

import (
	"encoding/json"
	"testing"
)

func TestParseQty(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    Qty
		wantErr bool
	}{
		{name: "a whole number of tablets", in: "20", want: 20000},
		{name: "one tablet", in: "1", want: 1000},
		{name: "half an ampoule", in: "0.5", want: 500},
		{name: "a quarter tablet", in: "0.25", want: 250},
		{name: "millilitres to three places", in: "2.125", want: 2125},
		{name: "trailing noughts are the same quantity", in: "2.500", want: 2500},
		{name: "no leading nought", in: ".5", want: 500},
		{name: "trailing point", in: "5.", want: 5000},
		{name: "a plus sign is allowed", in: "+12", want: 12000},
		{name: "a negative is parsed; the register refuses it elsewhere", in: "-3", want: -3000},
		{name: "spaces around it", in: "  7.5  ", want: 7500},
		{name: "thousands separator from a spreadsheet", in: "1,200", want: 1200000},
		{name: "nought", in: "0", want: 0},
		{name: "nought point nought", in: "0.000", want: 0},

		{name: "empty is refused", in: "", wantErr: true},
		{name: "spaces only", in: "   ", wantErr: true},
		{name: "a bare point", in: ".", wantErr: true},
		{name: "a sign only", in: "-", wantErr: true},
		{name: "four decimal places would be silently rounded, so it is refused", in: "0.0001", wantErr: true},
		{name: "exponent form has already lost digits", in: "1e5", wantErr: true},
		{name: "exponent form with a point", in: "1.5e3", wantErr: true},
		{name: "letters", in: "ten", wantErr: true},
		{name: "a unit typed into the quantity", in: "20 tablets", wantErr: true},
		{name: "two points", in: "1.2.3", wantErr: true},
		{name: "absurdly large", in: "99999999999999999999", wantErr: true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseQty(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("ParseQty(%q) = %v, wanted an error", c.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseQty(%q): %v", c.in, err)
			}
			if got != c.want {
				t.Errorf("ParseQty(%q) = %d thousandths, want %d", c.in, got, c.want)
			}
		})
	}
}

func TestQtyFormatting(t *testing.T) {
	cases := []struct {
		in            Qty
		wantCanonical string
		wantString    string
	}{
		{in: 0, wantCanonical: "0.000", wantString: "0"},
		{in: 1000, wantCanonical: "1.000", wantString: "1"},
		{in: 500, wantCanonical: "0.500", wantString: "0.5"},
		{in: 250, wantCanonical: "0.250", wantString: "0.25"},
		{in: 2125, wantCanonical: "2.125", wantString: "2.125"},
		{in: 20000, wantCanonical: "20.000", wantString: "20"},
		{in: -3000, wantCanonical: "-3.000", wantString: "-3"},
		{in: -500, wantCanonical: "-0.500", wantString: "-0.5"},
		{in: 1, wantCanonical: "0.001", wantString: "0.001"},
	}
	for _, c := range cases {
		if got := c.in.Canonical(); got != c.wantCanonical {
			t.Errorf("Qty(%d).Canonical() = %q, want %q", c.in, got, c.wantCanonical)
		}
		if got := c.in.String(); got != c.wantString {
			t.Errorf("Qty(%d).String() = %q, want %q", c.in, got, c.wantString)
		}
	}
}

// The point of an integer quantity is that this arithmetic is exact. A float
// would make these three assertions fail.
func TestQtyArithmeticIsExact(t *testing.T) {
	tenth, third := MustParseQty("0.1"), MustParseQty("0.2")
	if sum := tenth + third; sum != MustParseQty("0.3") {
		t.Errorf("0.1 + 0.2 = %s, want exactly 0.3", sum)
	}

	var balance Qty
	for i := 0; i < 10; i++ {
		balance += MustParseQty("0.1")
	}
	if balance != MustParseQty("1") {
		t.Errorf("ten lots of 0.1 = %s, want exactly 1", balance)
	}

	// A hundred half-ampoules out of fifty ampoules must land on exactly nought.
	balance = MustParseQty("50")
	for i := 0; i < 100; i++ {
		balance -= MustParseQty("0.5")
	}
	if balance != 0 {
		t.Errorf("fifty less a hundred halves = %s, want exactly 0", balance)
	}
}

func TestQtyJSONRoundTrip(t *testing.T) {
	for _, text := range []string{"0", "1", "0.5", "2.125", "20", "1000.001"} {
		original := MustParseQty(text)
		raw, err := json.Marshal(original)
		if err != nil {
			t.Fatalf("marshal %s: %v", text, err)
		}
		if raw[0] != '"' {
			t.Errorf("Qty %s marshalled as %s; a quantity must be a JSON string so no parser turns it into a float", text, raw)
		}
		var back Qty
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if back != original {
			t.Errorf("round trip of %s gave %s", text, back)
		}
	}
}

func TestQtyUnmarshalAcceptsBareNumbersWithoutAFloat(t *testing.T) {
	// A hand-edited data file or a script will write a bare JSON number. The
	// digits are parsed as text either way, so a value a float cannot hold
	// exactly still arrives intact.
	var q Qty
	if err := json.Unmarshal([]byte("2.125"), &q); err != nil {
		t.Fatalf("bare number: %v", err)
	}
	if q != 2125 {
		t.Errorf("bare 2.125 parsed as %d thousandths, want 2125", q)
	}
	if err := json.Unmarshal([]byte("null"), &q); err != nil {
		t.Fatalf("null: %v", err)
	}
	if q != 0 {
		t.Errorf("null parsed as %s, want 0", q)
	}
	if err := json.Unmarshal([]byte(`"not a number"`), &q); err == nil {
		t.Error("a quantity of \"not a number\" was accepted")
	}
}

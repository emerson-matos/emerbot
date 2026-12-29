package domain

import (
	"encoding/json"
	"math"
	"testing"
	"testing/quick"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestMoneyJSONIsReais(t *testing.T) {
	for m, want := range map[Money]string{
		0: "0.00", 5: "0.05", -5: "-0.05", 100: "1.00", 1990: "19.90",
		123456: "1234.56", -123456: "-1234.56",
		math.MaxInt64: "92233720368547758.07", math.MinInt64: "-92233720368547758.08",
	} {
		got, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("Marshal(%d) = %s, want %s", int64(m), got, want)
		}
	}
}

func TestMoneyJSONRoundTrips(t *testing.T) {
	roundTrips := func(centavos int64) bool {
		in := Money(centavos)
		raw, err := json.Marshal(in)
		if err != nil {
			return false
		}
		var out Money
		return json.Unmarshal(raw, &out) == nil && out == in
	}
	if err := quick.Check(roundTrips, &quick.Config{MaxCount: 10_000}); err != nil {
		t.Fatal(err)
	}
	for _, edge := range []int64{0, 1, -1, 99, -99, 100, math.MaxInt64, math.MinInt64} {
		if !roundTrips(edge) {
			t.Errorf("%d does not round-trip", edge)
		}
	}
}

func TestMoneyUnmarshalAcceptsWhatABrowserSends(t *testing.T) {
	for in, want := range map[string]Money{
		"0": 0, "12": 1200, "12.5": 1250, "12.50": 1250, "19.99": 1999, "-0.05": -5, "-0.5": -50, "0.07": 7,
	} {
		var got Money
		if err := json.Unmarshal([]byte(in), &got); err != nil || got != want {
			t.Errorf("Unmarshal(%s) = %d, %v; want %d", in, int64(got), err, int64(want))
		}
	}
}

func TestMoneyUnmarshalRefusesInsteadOfRounding(t *testing.T) {
	for _, in := range []string{
		"1.005", "0.30000000000000004", "1e3", "1.5e2", "1e-7", `"12.50"`, `""`, "true", "{}", "[]", "99999999999999999999",
	} {
		got := Money(42)
		if err := json.Unmarshal([]byte(in), &got); err == nil {
			t.Errorf("Unmarshal(%s) accepted as %d", in, int64(got))
		}
	}
}

// A patch body tells "absent" from "zero" by the pointer, so null must stay nil.
func TestMoneyPointerNull(t *testing.T) {
	var body struct{ A, B, C *Money }
	if err := json.Unmarshal([]byte(`{"A":null,"B":0}`), &body); err != nil {
		t.Fatal(err)
	}
	if body.A != nil || body.C != nil || body.B == nil || *body.B != 0 {
		t.Fatalf("got %+v", body)
	}
}

// The database keeps centavos: attributevalue must not pick up MarshalJSON.
func TestMoneyIsAnIntegerInDynamoDB(t *testing.T) {
	av, err := attributevalue.Marshal(Money(123456))
	if err != nil {
		t.Fatal(err)
	}
	n, ok := av.(*types.AttributeValueMemberN)
	if !ok || n.Value != "123456" {
		t.Fatalf("got %#v, want N 123456", av)
	}
	var back Money
	if err := attributevalue.Unmarshal(av, &back); err != nil || back != 123456 {
		t.Fatalf("got %d, %v", int64(back), err)
	}
}

func TestMoneyFromReaisRounds(t *testing.T) {
	for in, want := range map[float64]Money{19.99: 1999, -19.99: -1999, 0.1 + 0.2: 30, 1234.56: 123456, 0: 0} {
		if got := MoneyFromReais(in); got != want {
			t.Errorf("MoneyFromReais(%v) = %d, want %d", in, int64(got), int64(want))
		}
	}
}

func TestMoneyBRL(t *testing.T) {
	for m, want := range map[Money]string{
		0: "R$ 0,00", 5: "R$ 0,05", -5: "-R$ 0,05", 99999: "R$ 999,99", 100000: "R$ 1.000,00", 123456789: "R$ 1.234.567,89",
	} {
		if got := m.BRL(); got != want {
			t.Errorf("BRL(%d) = %q, want %q", int64(m), got, want)
		}
	}
}

package llm

import (
	"strconv"
	"testing"
	"time"

	"travel-app/internal/traveldata"
)

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func TestPromptBagOverrides(t *testing.T) {
	cases := []struct {
		name                   string
		prompt                 string
		wantCarryOn, wantCheck *int
	}{
		{"no bag cue", "flights from ORD to LHR on 2027-03-10", nil, nil},
		{"one checked bag cue", "flight to London with 1 checked bag and 1 carry-on", nil, nil},
		{"no checked bags", "flight to London, no checked bags", nil, intPtr(0)},
		{"carry-on only", "flights to Tokyo carry-on only", nil, intPtr(0)},
		{"just a carry-on", "just a carry-on to Dublin please", nil, intPtr(0)},
		{"no bags at all", "flying to Rome with no bags", intPtr(0), intPtr(0)},
		{"no carry-on", "checked bags only to Madrid", intPtr(0), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			carryOn, checked := promptBagOverrides(tc.prompt)
			if !equalIntPtr(carryOn, tc.wantCarryOn) || !equalIntPtr(checked, tc.wantCheck) {
				t.Fatalf("promptBagOverrides(%q) = (%v, %v), want (%v, %v)",
					tc.prompt, deref(carryOn), deref(checked), deref(tc.wantCarryOn), deref(tc.wantCheck))
			}
		})
	}
}

func TestApplyTravelDefaults_DomesticAndInternational(t *testing.T) {
	t.Run("domestic defaults", func(t *testing.T) {
		intent := &FlightSearchIntent{Origin: "ORD", Destination: "LAX", CabinClass: "Economy"}
		criteria := ApplyTravelDefaults(intent, traveldata.TripPreferenceOverrides{})

		if criteria.Scope != traveldata.ScopeDomestic {
			t.Fatalf("scope = %q, want domestic", criteria.Scope)
		}
		if intent.CarryOnBags != 1 || intent.CheckedBags != 0 {
			t.Fatalf("bags = (%d, %d), want (1, 0)", intent.CarryOnBags, intent.CheckedBags)
		}
		if intent.RouteScope != string(traveldata.ScopeDomestic) {
			t.Fatalf("intent.RouteScope = %q, want domestic", intent.RouteScope)
		}
	})

	t.Run("international default is one suitcase", func(t *testing.T) {
		intent := &FlightSearchIntent{Origin: "ORD", Destination: "LHR", CabinClass: ""}
		ApplyTravelDefaults(intent, traveldata.TripPreferenceOverrides{})

		if intent.CabinClass != "Economy" {
			t.Fatalf("cabinClass = %q, want Economy", intent.CabinClass)
		}
		if intent.CarryOnBags != 1 || intent.CheckedBags != 1 {
			t.Fatalf("bags = (%d, %d), want (1, 1)", intent.CarryOnBags, intent.CheckedBags)
		}
		if len(intent.DefaultedFields) != 3 {
			t.Fatalf("defaultedFields = %v, want all three fields", intent.DefaultedFields)
		}
	})

	t.Run("parsed bag counts are treated as stated", func(t *testing.T) {
		intent := &FlightSearchIntent{Origin: "ORD", Destination: "LHR", CheckedBags: 2, CarryOnBags: 1, CabinClass: "Business"}
		ApplyTravelDefaults(intent, traveldata.TripPreferenceOverrides{})

		if intent.CheckedBags != 2 || intent.CarryOnBags != 1 || intent.CabinClass != "Business" {
			t.Fatalf("stated values were overwritten: %+v", intent)
		}
		if len(intent.DefaultedFields) != 0 {
			t.Fatalf("defaultedFields = %v, want none", intent.DefaultedFields)
		}
	})

	t.Run("explicit zero override survives", func(t *testing.T) {
		intent := &FlightSearchIntent{Origin: "ORD", Destination: "NRT", CabinClass: "Economy"}
		ApplyTravelDefaults(intent, traveldata.TripPreferenceOverrides{CheckedBags: intPtr(0)})

		if intent.CheckedBags != 0 {
			t.Fatalf("checkedBags = %d, want the explicit 0", intent.CheckedBags)
		}
	})
}

// resolveTravelDefaults is the boundary used by PrepareFlightSearchIntent: structured
// request pointers decide whether a default applies, and prompt cues act as explicit zeros.
func TestResolveTravelDefaults_RequestAndPromptBoundaries(t *testing.T) {
	t.Run("omitted request fields get defaults", func(t *testing.T) {
		intent := &FlightSearchIntent{Origin: "ORD", Destination: "LHR"}
		resolveTravelDefaults(intent, LLMSearchRequest{Origin: "ORD", Destination: "LHR"})
		if intent.CheckedBags != 1 {
			t.Fatalf("checkedBags = %d, want the international suitcase default 1", intent.CheckedBags)
		}
	})

	t.Run("explicit zero in request wins over the suitcase default", func(t *testing.T) {
		intent := &FlightSearchIntent{Origin: "ORD", Destination: "LHR"}
		resolveTravelDefaults(intent, LLMSearchRequest{
			Origin:      "ORD",
			Destination: "LHR",
			CheckedBags: intPtr(0),
		})
		if intent.CheckedBags != 0 {
			t.Fatalf("checkedBags = %d, want 0", intent.CheckedBags)
		}
	})

	t.Run("prompt cue for no checked bags wins over the suitcase default", func(t *testing.T) {
		intent := &FlightSearchIntent{Origin: "ORD", Destination: "LHR"}
		resolveTravelDefaults(intent, LLMSearchRequest{
			Prompt: "cheapest flight from ORD to LHR, carry-on only",
		})
		if intent.CheckedBags != 0 {
			t.Fatalf("checkedBags = %d, want 0 from the carry-on-only cue", intent.CheckedBags)
		}
		if intent.CarryOnBags != 1 {
			t.Fatalf("carryOnBags = %d, want 1", intent.CarryOnBags)
		}
	})
}

func TestPrepareFlightSearchIntent_AppliesDefaultsAndRecordsAssumptions(t *testing.T) {
	depDate := time.Now().AddDate(0, 2, 0).Format("2006-01-02")

	t.Run("structured international search without bags", func(t *testing.T) {
		intent, err := PrepareFlightSearchIntent(t.Context(), LLMSearchRequest{
			Origin:        "ORD",
			Destination:   "LHR",
			DepartureDate: depDate,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if intent.CabinClass != "Economy" {
			t.Fatalf("cabinClass = %q, want Economy", intent.CabinClass)
		}
		if intent.CarryOnBags != 1 || intent.CheckedBags != 1 {
			t.Fatalf("bags = (%d, %d), want (1, 1)", intent.CarryOnBags, intent.CheckedBags)
		}
		if intent.RouteScope != "international" {
			t.Fatalf("routeScope = %q, want international", intent.RouteScope)
		}
	})

	t.Run("structured domestic search without bags", func(t *testing.T) {
		intent, err := PrepareFlightSearchIntent(t.Context(), LLMSearchRequest{
			Origin:        "ORD",
			Destination:   "LAX",
			DepartureDate: depDate,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if intent.CarryOnBags != 1 || intent.CheckedBags != 0 {
			t.Fatalf("bags = (%d, %d), want (1, 0)", intent.CarryOnBags, intent.CheckedBags)
		}
	})

	t.Run("structured overrides are respected", func(t *testing.T) {
		intent, err := PrepareFlightSearchIntent(t.Context(), LLMSearchRequest{
			Origin:        "ORD",
			Destination:   "LHR",
			DepartureDate: depDate,
			CabinClass:    "Business",
			CarryOnBags:   intPtr(0),
			CheckedBags:   intPtr(2),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if intent.CabinClass != "Business" {
			t.Fatalf("cabinClass = %q, want Business", intent.CabinClass)
		}
		if intent.CarryOnBags != 0 || intent.CheckedBags != 2 {
			t.Fatalf("bags = (%d, %d), want (0, 2)", intent.CarryOnBags, intent.CheckedBags)
		}
		if len(intent.DefaultedFields) != 0 {
			t.Fatalf("defaultedFields = %v, want none", intent.DefaultedFields)
		}
	})
}

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func deref(v *int) string {
	if v == nil {
		return "nil"
	}
	return strconv.Itoa(*v)
}

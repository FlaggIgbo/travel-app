package traveldata

import "testing"

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func TestRouteScopeFor(t *testing.T) {
	cases := []struct {
		name               string
		origin, dest, want string
	}{
		{"domestic airports", "ORD", "LAX", string(ScopeDomestic)},
		{"domestic metro codes", "NYC", "CHI", string(ScopeDomestic)},
		{"international airports", "ORD", "LHR", string(ScopeInternational)},
		{"international metro to airport", "LON", "JFK", string(ScopeInternational)},
		{"cross border to canada", "BOS", "YYZ", string(ScopeInternational)},
		{"lowercase input", "ord", "lhr", string(ScopeInternational)},
		{"unresolvable endpoint is unknown", "ORD", "ZZZ", string(ScopeUnknown)},
		{"empty endpoint is unknown", "", "LAX", string(ScopeUnknown)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(RouteScopeFor(tc.origin, tc.dest)); got != tc.want {
				t.Fatalf("RouteScopeFor(%q, %q) = %q, want %q", tc.origin, tc.dest, got, tc.want)
			}
		})
	}
}

func TestIsInternationalRoute(t *testing.T) {
	if IsInternationalRoute("ORD", "LAX") {
		t.Error("ORD->LAX must not be international")
	}
	if !IsInternationalRoute("ORD", "LHR") {
		t.Error("ORD->LHR must be international")
	}
	if IsInternationalRoute("ORD", "ZZZ") {
		t.Error("an unresolved route must not be treated as international")
	}
}

func TestDefaultBagsFor(t *testing.T) {
	carryOn, checked := DefaultBagsFor(ScopeDomestic)
	if carryOn != 1 || checked != 0 {
		t.Fatalf("domestic defaults = (%d, %d), want (1, 0)", carryOn, checked)
	}
	carryOn, checked = DefaultBagsFor(ScopeInternational)
	if carryOn != 1 || checked != 1 {
		t.Fatalf("international defaults = (%d, %d), want (1, 1)", carryOn, checked)
	}
	// Unknown scope must not invent a checked-bag fee.
	carryOn, checked = DefaultBagsFor(ScopeUnknown)
	if carryOn != 1 || checked != 0 {
		t.Fatalf("unknown-scope defaults = (%d, %d), want (1, 0)", carryOn, checked)
	}
}

func TestResolveTripCriteria_DomesticDefaults(t *testing.T) {
	got := ResolveTripCriteria("ord", "lax", TripPreferenceOverrides{})

	if got.Scope != ScopeDomestic {
		t.Fatalf("scope = %q, want %q", got.Scope, ScopeDomestic)
	}
	if got.CabinClass != DefaultCabinClass {
		t.Fatalf("cabinClass = %q, want %q", got.CabinClass, DefaultCabinClass)
	}
	if got.CarryOnBags != 1 || got.CheckedBags != 0 {
		t.Fatalf("bags = (%d, %d), want (1, 0)", got.CarryOnBags, got.CheckedBags)
	}
	if got.Origin != "ORD" || got.Destination != "LAX" {
		t.Fatalf("codes = %q->%q, want ORD->LAX", got.Origin, got.Destination)
	}
	want := []string{"cabinClass", "carryOnBags", "checkedBags"}
	if !equalStrings(got.DefaultedFields, want) {
		t.Fatalf("defaultedFields = %v, want %v", got.DefaultedFields, want)
	}
}

func TestResolveTripCriteria_InternationalDefaultsOneSuitcase(t *testing.T) {
	got := ResolveTripCriteria("ORD", "LHR", TripPreferenceOverrides{})

	if got.Scope != ScopeInternational {
		t.Fatalf("scope = %q, want %q", got.Scope, ScopeInternational)
	}
	if got.CabinClass != "Economy" {
		t.Fatalf("cabinClass = %q, want Economy", got.CabinClass)
	}
	if got.CarryOnBags != 1 || got.CheckedBags != 1 {
		t.Fatalf("bags = (%d, %d), want (1, 1): one carry-on and one suitcase", got.CarryOnBags, got.CheckedBags)
	}
}

func TestResolveTripCriteria_OverridesWin(t *testing.T) {
	got := ResolveTripCriteria("ORD", "LHR", TripPreferenceOverrides{
		CabinClass:  strPtr("Business"),
		CarryOnBags: intPtr(2),
		CheckedBags: intPtr(3),
	})

	if got.CabinClass != "Business" {
		t.Fatalf("cabinClass = %q, want Business", got.CabinClass)
	}
	if got.CarryOnBags != 2 || got.CheckedBags != 3 {
		t.Fatalf("bags = (%d, %d), want (2, 3)", got.CarryOnBags, got.CheckedBags)
	}
	if len(got.DefaultedFields) != 0 {
		t.Fatalf("defaultedFields = %v, want none", got.DefaultedFields)
	}
}

// The critical case: an explicit zero must never be replaced by the international
// one-suitcase default.
func TestResolveTripCriteria_ExplicitZeroSurvivesInternationalDefault(t *testing.T) {
	got := ResolveTripCriteria("ORD", "NRT", TripPreferenceOverrides{
		CheckedBags: intPtr(0),
	})

	if got.CheckedBags != 0 {
		t.Fatalf("checkedBags = %d, want 0 (explicit override of the international suitcase default)", got.CheckedBags)
	}
	if got.CarryOnBags != 1 {
		t.Fatalf("carryOnBags = %d, want 1 (still defaulted)", got.CarryOnBags)
	}
	for _, field := range got.DefaultedFields {
		if field == "checkedBags" {
			t.Fatal("checkedBags was explicitly set and must not be reported as defaulted")
		}
	}
}

func TestResolveTripCriteria_BlankCabinClassFallsBackToEconomy(t *testing.T) {
	got := ResolveTripCriteria("ORD", "LAX", TripPreferenceOverrides{CabinClass: strPtr("   ")})
	if got.CabinClass != "Economy" {
		t.Fatalf("cabinClass = %q, want Economy", got.CabinClass)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

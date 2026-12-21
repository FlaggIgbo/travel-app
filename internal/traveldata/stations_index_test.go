package traveldata

import "testing"

func TestEmbeddedStationsRegistryNativeIDs(t *testing.T) {
	cases := []struct {
		query    string
		wantCode string
		wantCity string
		wantTZ   string
	}{
		{"NYP", "NYP", "NYC", "America/New_York"},
		{"PABT", "PABT", "NYC", "America/New_York"},
		{"8727100", "XPG", "PAR", "Europe/Paris"},       // UIC Paris Gare du Nord
		{"9100STPANCI", "STP", "LON", "Europe/London"}, // NaPTAN London St Pancras
		{"8000105", "FRX", "FRA", "Europe/Berlin"},     // UIC Frankfurt Hbf
		{"8503000", "ZDH", "ZRH", "Europe/Zurich"},     // UIC Zurich HB
		{"place-sstat", "BOS", "BOS", "America/New_York"},
		{"Paris Gare du Nord", "XPG", "PAR", "Europe/Paris"},
	}

	for _, tc := range cases {
		st, ok := LookupStation(tc.query)
		if !ok {
			t.Fatalf("LookupStation(%q) not found", tc.query)
		}
		if st.Code != tc.wantCode || st.CityCode != tc.wantCity || st.Timezone != tc.wantTZ {
			t.Errorf("LookupStation(%q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.query, st.Code, st.CityCode, st.Timezone, tc.wantCode, tc.wantCity, tc.wantTZ)
		}
	}

	// Verify ResolveLocationForType uses stations_dataset for rail/bus IDs
	res, ok := ResolveLocationForType("train", "8727100", "")
	if !ok || res.CityCode != "PAR" || res.IANATimezone != "Europe/Paris" || res.Source != "stations_dataset" {
		t.Fatalf("expected UIC 8727100 to resolve via stations_dataset, got %+v (ok=%v)", res, ok)
	}
}

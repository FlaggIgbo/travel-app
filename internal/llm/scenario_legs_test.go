package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"travel-app/internal/places"
	"travel-app/internal/stays"
)

// stubGeocoder answers the handful of addresses used by the benchmark scenario.
type stubGeocoder struct {
	calls int
	fail  bool
}

func (g *stubGeocoder) Lookup(_ context.Context, query string) (places.Place, error) {
	g.calls++
	if g.fail {
		return places.Place{}, errors.New("geocoder unavailable")
	}
	lower := strings.ToLower(query)
	switch {
	case strings.Contains(lower, "wacker"):
		return places.Place{
			Query: query, DisplayName: "233 South Wacker Drive, Chicago, Illinois",
			Point: places.Point{Lat: 41.8789, Lon: -87.6359},
			Class: "building", Type: "house", Addresstype: "house",
			HouseNumber: "233", Road: "South Wacker Drive", City: "Chicago",
			Country: "United States", Source: "nominatim",
		}, nil
	case strings.Contains(lower, "cedar"):
		return places.Place{
			Query: query, DisplayName: "The Cedar, 12-34 45th Avenue, Forest Hills",
			Point: places.Point{Lat: 40.7447, Lon: -73.9485},
			Class: "tourism", Type: "hotel", Addresstype: "hotel",
			HouseNumber: "12-34", Road: "45th Avenue", City: "Forest Hills",
			Country: "United States", Source: "nominatim",
		}, nil
	case strings.Contains(lower, "5th ave"):
		return places.Place{
			Query: query, DisplayName: "350 5th Avenue, New York",
			Point: places.Point{Lat: 40.7484, Lon: -73.9857},
			Class: "building", Type: "office", Addresstype: "building",
			HouseNumber: "350", Road: "5th Avenue", City: "New York",
			Country: "United States", Source: "nominatim",
		}, nil
	}
	return places.Place{}, places.ErrNoMatch
}

// stubRates always prices a stay at a fixed nightly rate.
type stubRates struct{ nightly float64 }

func (s stubRates) Rate(_ context.Context, req stays.RateRequest) stays.Quote {
	quote := stays.Quote{
		Provider: "xotelo", HotelName: req.HotelName,
		CheckIn: req.CheckIn, CheckOut: req.CheckOut,
		Nights: 2, Currency: "USD", PricingStatus: stays.PricingPriced,
		ObservationCount: 3,
	}
	nightly := s.nightly
	quote.NightlyUSD = &nightly
	total := nightly * float64(quote.Nights)
	quote.TotalUSD = &total
	return quote
}

const legScenarioAnchorISO = "2026-12-28T15:00:00-05:00"

func benchmarkLegTemplate(lodging bool) ScenarioTemplate {
	tmpl := ScenarioTemplate{
		Origin:      ScenarioPlaceSpec{Query: "233 S Wacker Dr", CityHint: "Chicago"},
		Destination: ScenarioPlaceSpec{Query: "Forest Hills", CityHint: "New York", MetroHint: "NYC"},
		Schedule: ScenarioDateSpec{
			Mode:              "anchor_loop",
			AnchorYear:        2026,
			AnchorMonth:       12,
			AnchorDays:        []int{28},
			OutboundDayOffset: -1,
			ReturnDayOffset:   0,
		},
		AnchorEvent: &AnchorEventSpec{
			Title:          "meeting",
			Location:       ScenarioPlaceSpec{Query: "350 5th Ave, 5th Floor", CityHint: "New York", MetroHint: "NYC"},
			StartTimeLocal: "15:00",
			EndTimeLocal:   "17:00",
			TimezoneHint:   "EST",
		},
		Outbound: ScenarioLegRule{
			TimeWindow:        "late_evening",
			PreferredAirlines: []string{"AA"},
			CarrierRequired:   true,
			CarrierMentioned:  true,
		},
		Return: ScenarioLegRule{
			TimeWindow:       "after_anchor",
			EarliestDepLocal: "17:00",
		},
		Traveler:  ScenarioTraveler{Passengers: 1, CabinClass: "Economy", CarryOnBags: 1},
		RawPrompt: "benchmark",
	}
	if lodging {
		tmpl.Lodging = ScenarioLodgingSpec{
			Mentioned:     true,
			NameOrAddress: "The Cedar, 12-34 45th Ave",
			KindHint:      "unknown",
		}
	}
	return tmpl
}

func expandLegScenario(t *testing.T, lodging bool) *ExpandedScenarioSet {
	t.Helper()
	refTime := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	tmpl := benchmarkLegTemplate(lodging)
	set, err := ExpandScenarioTemplate(&tmpl, refTime, ScenarioExpandOptions{})
	if err != nil {
		t.Fatalf("ExpandScenarioTemplate failed: %v", err)
	}
	if len(set.Scenarios) == 0 {
		t.Fatal("expected at least one expanded scenario")
	}
	return set
}

func planScenario(t *testing.T, set *ExpandedScenarioSet, opts LegPlannerOptions) LegPlan {
	t.Helper()
	if opts.Now.IsZero() {
		opts.Now = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	}
	planner := NewLegPlanner(opts)
	plan, err := planner.Plan(context.Background(), set.Template, set.Scenarios[0], set.Origin, set.Destination)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	return plan
}

func legKinds(plan LegPlan) []LegKind {
	kinds := make([]LegKind, 0, len(plan.Legs))
	for _, leg := range plan.Legs {
		kinds = append(kinds, leg.Kind)
	}
	return kinds
}

func TestLegPlan_AddressesBecomeConcreteDoorToDoorChain(t *testing.T) {
	set := expandLegScenario(t, true)
	plan := planScenario(t, set, LegPlannerOptions{Geocoder: &stubGeocoder{}})

	wantKindOrder := []LegKind{
		LegKindGround, // home -> departure airport
		LegKindFlight, // CHI -> NYC
		LegKindGround, // arrival airport -> lodging
		LegKindGround, // lodging -> anchor address
		LegKindAnchor, // meeting
		LegKindGround, // anchor -> return airport
		LegKindFlight, // NYC -> CHI
		LegKindGround, // arrival airport -> home
	}
	got := legKinds(plan)
	if len(got) != len(wantKindOrder) {
		t.Fatalf("expected %d legs, got %d: %v", len(wantKindOrder), len(got), got)
	}
	for i := range wantKindOrder {
		if got[i] != wantKindOrder[i] {
			t.Fatalf("leg %d kind = %s, want %s (chain: %v)", i+1, got[i], wantKindOrder[i], got)
		}
	}

	// Sequence numbers must be 1..N with stable ids.
	for i, leg := range plan.Legs {
		if leg.Sequence != i+1 {
			t.Fatalf("leg %d has sequence %d", i, leg.Sequence)
		}
	}

	// Street addresses must be geocoded, not passed through as free text.
	home := plan.Legs[0].From
	if home.ResolutionStatus != "verified" || home.Point == nil {
		t.Fatalf("expected a verified home endpoint, got %+v", home)
	}
	if home.DisplayAddress == "" || !strings.Contains(home.DisplayAddress, "Wacker") {
		t.Fatalf("expected a resolved street address, got %q", home.DisplayAddress)
	}
	if home.ResolvedType != "house" {
		t.Fatalf("expected the geocoder's place type to survive, got %q", home.ResolvedType)
	}

	// The first ground leg must land on a CHI airport chosen by distance.
	departureAirport := plan.Legs[0].To
	if departureAirport.Kind != "airport" || departureAirport.MetroCode != "CHI" {
		t.Fatalf("expected a CHI airport endpoint, got %+v", departureAirport)
	}
	if departureAirport.AirportCode != "MDW" && departureAirport.AirportCode != "ORD" {
		t.Fatalf("expected MDW/ORD, got %q", departureAirport.AirportCode)
	}

	// Flights stay unpriced in the solve phase: prices come from real offers only.
	for _, idx := range []int{1, 6} {
		leg := plan.Legs[idx]
		if leg.PricingStatus != LegPricingUnpriced || leg.UnpricedReason != legUnpricedFlightsNotSearched {
			t.Fatalf("flight leg %d should be unpriced pending search, got %q/%q", idx+1, leg.PricingStatus, leg.UnpricedReason)
		}
		if leg.FlightIntent == nil {
			t.Fatalf("flight leg %d must carry its search intent", idx+1)
		}
	}
	if !strings.Contains(plan.Legs[1].Window.EarliestISO, "-05:00") && !strings.Contains(plan.Legs[1].Window.EarliestISO, "-06:00") {
		t.Fatalf("expected an outbound window in origin local time, got %q", plan.Legs[1].Window.EarliestISO)
	}

	// Anchor leg carries the resolved event window.
	anchor := plan.Legs[4]
	if anchor.StartISO != legScenarioAnchorISO {
		t.Fatalf("anchor start = %q, want %q", anchor.StartISO, legScenarioAnchorISO)
	}
	if anchor.EndISO != "2026-12-28T17:00:00-05:00" {
		t.Fatalf("unexpected anchor end %q", anchor.EndISO)
	}

	// Leg 4 must leave early enough to reach the door before the anchor starts.
	toAnchor := plan.Legs[3]
	if toAnchor.Window.LatestISO != legScenarioAnchorISO {
		t.Fatalf("expected the to-anchor leg to be bounded by the anchor start, got %q", toAnchor.Window.LatestISO)
	}
	if toAnchor.Window.RecommendedStartISO == "" {
		t.Fatal("expected a recommended departure time derived from the ground duration")
	}
	recommended, err := time.Parse(time.RFC3339, toAnchor.Window.RecommendedStartISO)
	if err != nil {
		t.Fatalf("bad recommended start: %v", err)
	}
	anchorStart, _ := time.Parse(time.RFC3339, legScenarioAnchorISO)
	if !recommended.Before(anchorStart) {
		t.Fatalf("recommended departure %s must precede the anchor start %s", recommended, anchorStart)
	}
	if gap := anchorStart.Sub(recommended); int(gap.Minutes()) != toAnchor.DurationMinutes {
		t.Fatalf("recommended departure should be exactly the ground duration before the anchor: %v vs %d min", gap, toAnchor.DurationMinutes)
	}

	// The return ground leg must start after the anchor ends.
	returnGround := plan.Legs[5]
	if returnGround.Window.EarliestISO != "2026-12-28T17:00:00-05:00" {
		t.Fatalf("expected the return ground leg to start after the anchor, got %q", returnGround.Window.EarliestISO)
	}
	if !strings.Contains(returnGround.Window.Timezone, "New_York") {
		t.Fatalf("expected destination timezone on the return ground leg, got %q", returnGround.Window.Timezone)
	}

	// Ground legs without a fare provider must be unpriced with a directions link.
	for _, leg := range plan.Legs {
		if leg.Kind != LegKindGround || leg.PricingStatus == LegPricingUnpriced {
			continue
		}
		t.Fatalf("ground leg %d unexpectedly priced as %q", leg.Sequence, leg.PricingStatus)
	}
	if len(plan.Legs[0].Links) == 0 {
		t.Fatal("unpriced ground leg must carry a directions link")
	}

	// Multi-airport destination: the solver keeps alternatives so offers can be priced
	// door-to-door per airport.
	arrivalGround := plan.Legs[2]
	if len(arrivalGround.GroundAlternatives) == 0 {
		t.Fatal("expected alternative NYC airports on the arrival ground leg")
	}
	for _, alt := range arrivalGround.GroundAlternatives {
		if alt.AirportCode == "" {
			t.Fatalf("alternative missing airport code: %+v", alt)
		}
	}
}

func TestLegPlan_LodgingIsPricedWhenNamedAndRateProviderAvailable(t *testing.T) {
	set := expandLegScenario(t, true)
	plan := planScenario(t, set, LegPlannerOptions{
		Geocoder: &stubGeocoder{},
		Rates:    stubRates{nightly: 199},
	})

	if !plan.LodgingRequired {
		t.Fatal("expected lodging to be required when the prompt names a place to stay")
	}
	if len(plan.Stays) != 1 {
		t.Fatalf("expected exactly one stay span, got %d", len(plan.Stays))
	}
	stay := plan.Stays[0]
	if stay.PricingStatus != LegPricingPriced {
		t.Fatalf("expected a priced stay, got %q (%s)", stay.PricingStatus, stay.UnpricedReason)
	}
	if stay.CostUSD == nil || *stay.CostUSD != 398 {
		t.Fatalf("expected a 398 stay total, got %v", stay.CostUSD)
	}
	if stay.StartISO != "2026-12-27T15:00:00-05:00" || stay.EndISO != "2026-12-28T11:00:00-05:00" {
		t.Fatalf("unexpected stay window %q..%q", stay.StartISO, stay.EndISO)
	}
	if plan.PricedTotalUSD == nil || *plan.PricedTotalUSD != 398 {
		t.Fatalf("expected the plan total to include the priced stay, got %v", plan.PricedTotalUSD)
	}
	if stay.From.LodgingKind != "hotel" {
		t.Fatalf("expected the stay endpoint to be classified from the resolved place, got %q", stay.From.LodgingKind)
	}
}

func TestLegPlan_NoLodgingByDefault(t *testing.T) {
	set := expandLegScenario(t, false)
	plan := planScenario(t, set, LegPlannerOptions{
		Geocoder: &stubGeocoder{},
		Rates:    stubRates{nightly: 199},
	})

	if plan.LodgingRequired {
		t.Fatal("lodging must not be required when the prompt never named a stay")
	}
	if len(plan.Stays) != 0 {
		t.Fatalf("expected no stay spans, got %+v", plan.Stays)
	}
	// Without a lodging stop, the arrival ground leg goes straight to the anchor place.
	if got := len(plan.Legs); got != 7 {
		t.Fatalf("expected 7 legs without lodging, got %d: %v", got, legKinds(plan))
	}
	var found bool
	for _, assumption := range plan.Assumptions {
		if assumption.Field == "lodging" && strings.Contains(assumption.Assumption, "No lodging cost assumed") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected an explicit no-lodging assumption, got %+v", plan.Assumptions)
	}
}

func TestLegPlan_UnresolvedAddressesStayExplicit(t *testing.T) {
	set := expandLegScenario(t, true)
	plan := planScenario(t, set, LegPlannerOptions{Geocoder: &stubGeocoder{fail: true}})

	groundLegs := 0
	for _, leg := range plan.Legs {
		if leg.Kind != LegKindGround {
			continue
		}
		groundLegs++
		if leg.From.ResolutionStatus != "unresolved" && leg.To.ResolutionStatus != "unresolved" {
			// The airport endpoint is still verified via embedded airport coordinates.
			if leg.From.Kind != "airport" && leg.To.Kind != "airport" {
				t.Fatalf("leg %d: expected an unresolved endpoint, got %+v -> %+v", leg.Sequence, leg.From, leg.To)
			}
		}
		if leg.PricingStatus == LegPricingUnpriced && leg.UnpricedReason == "" {
			t.Fatalf("leg %d: unpriced legs must state why", leg.Sequence)
		}
	}
	if groundLegs == 0 {
		t.Fatal("expected ground legs even when geocoding fails")
	}
	// With no coordinates we must not claim a duration.
	for _, leg := range plan.Legs {
		if leg.Kind == LegKindGround && leg.DurationMinutes != 0 && leg.PricingStatus == LegPricingUnpriced &&
			leg.UnpricedReason == legUnpricedAddressNotResolved {
			t.Fatalf("leg %d claims a duration for an unresolved address", leg.Sequence)
		}
	}
}

func TestLegPlan_HeuristicGroundCostsAreOptIn(t *testing.T) {
	set := expandLegScenario(t, false)

	unpriced := planScenario(t, set, LegPlannerOptions{Geocoder: &stubGeocoder{}})
	heuristic := planScenario(t, set, LegPlannerOptions{Geocoder: &stubGeocoder{}, HeuristicGroundCosts: true})

	for _, leg := range unpriced.Legs {
		if leg.Kind == LegKindGround && leg.CostUSD != nil {
			t.Fatalf("leg %d: no fare source should mean no cost", leg.Sequence)
		}
	}
	labelled := 0
	for _, leg := range heuristic.Legs {
		if leg.Kind == LegKindGround && leg.PricingStatus == LegPricingHeuristic {
			labelled++
		}
	}
	if labelled == 0 {
		t.Fatal("expected heuristic ground costs when explicitly enabled")
	}
	if heuristic.PricedTotalUSD != nil {
		t.Fatalf("heuristic estimates must not be folded into the priced total, got %v", *heuristic.PricedTotalUSD)
	}
}

func TestAttachScenarioLegPlans_ReportsFailuresWithoutFailingTheSolve(t *testing.T) {
	set := expandLegScenario(t, false)

	okPlanner := NewLegPlanner(LegPlannerOptions{Geocoder: &stubGeocoder{}})
	AttachScenarioLegPlans(context.Background(), set, okPlanner)
	if set.LegPlanning == nil || set.LegPlanning.Status != "ok" {
		t.Fatalf("expected ok leg planning, got %+v", set.LegPlanning)
	}
	if set.LegPlanning.Planned != len(set.Scenarios) {
		t.Fatalf("planned %d of %d scenarios", set.LegPlanning.Planned, len(set.Scenarios))
	}
	for _, scenario := range set.Scenarios {
		if scenario.LegPlan == nil {
			t.Fatalf("scenario %s has no leg plan", scenario.ID)
		}
	}

	failing := expandLegScenario(t, false)
	AttachScenarioLegPlans(context.Background(), failing, failingPlanner{})
	if failing.LegPlanning == nil || failing.LegPlanning.Status != "failed" {
		t.Fatalf("expected a failed planning status, got %+v", failing.LegPlanning)
	}
	if failing.LegPlanning.Failed != len(failing.Scenarios) {
		t.Fatalf("expected %d failures, got %d", len(failing.Scenarios), failing.LegPlanning.Failed)
	}
	if len(failing.Scenarios) > 0 && failing.Scenarios[0].LegPlan != nil {
		t.Fatal("failed planning must not attach a plan")
	}
}

type failingPlanner struct{}

func (failingPlanner) Plan(context.Context, ScenarioTemplate, ScenarioCandidate, ResolvedScenarioHub, ResolvedScenarioHub) (LegPlan, error) {
	return LegPlan{}, errors.New("boom")
}

// benchmarkLegTemplateJSON renders the template exactly as the LLM must return it,
// including every schema-required field.
func benchmarkLegTemplateJSON(t *testing.T, lodging bool) string {
	t.Helper()
	lodgingJSON := map[string]any{"mentioned": false, "nameOrAddress": "", "kindHint": ""}
	if lodging {
		lodgingJSON = map[string]any{
			"mentioned":     true,
			"nameOrAddress": "The Cedar, 12-34 45th Ave",
			"kindHint":      "unknown",
		}
	}
	payload := map[string]any{
		"origin":      map[string]any{"query": "233 S Wacker Dr", "cityHint": "Chicago", "metroHint": ""},
		"destination": map[string]any{"query": "Forest Hills", "cityHint": "New York", "metroHint": "NYC"},
		"lodging":     lodgingJSON,
		"schedule": map[string]any{
			"mode": "anchor_loop", "anchorYear": 2026, "anchorMonth": 12,
			"anchorDays": []int{28}, "outboundDayOffset": -1, "returnDayOffset": 0,
			"rangeStart": "", "rangeEnd": "", "frequency": "",
		},
		"anchorEvent": map[string]any{
			"title":          "meeting",
			"location":       map[string]any{"query": "350 5th Ave, 5th Floor", "cityHint": "New York", "metroHint": "NYC"},
			"startTimeLocal": "15:00",
			"endTimeLocal":   "17:00",
			"timezoneHint":   "EST",
		},
		"outbound": map[string]any{
			"timeWindow": "late_evening", "earliestDepLocal": "", "latestArrLocal": "",
			"preferredAirlines": []string{"AA"}, "carrierRequired": true, "carrierMentioned": true,
			"directOnly": false, "maxStops": 0,
		},
		"return": map[string]any{
			"timeWindow": "after_anchor", "earliestDepLocal": "17:00", "latestArrLocal": "",
			"preferredAirlines": []string{}, "carrierRequired": false, "carrierMentioned": false,
			"directOnly": false, "maxStops": 0,
		},
		"traveler": map[string]any{
			"passengers": 1, "cabinClass": "Economy", "carryOnBags": 1, "checkedBags": 0, "maxPriceUsd": 0,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal template: %v", err)
	}
	return string(raw)
}

func TestPrepareScenarioSearch_IncludeLegPlansUsesDefaultPlanner(t *testing.T) {
	origFactory := defaultLegPlannerFactory
	t.Cleanup(func() { defaultLegPlannerFactory = origFactory })
	defaultLegPlannerFactory = func(context.Context) ScenarioLegPlanner {
		return NewLegPlanner(LegPlannerOptions{
			Geocoder: &stubGeocoder{},
			Now:      time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC),
		})
	}

	origNow := nowFunc
	nowFunc = func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { nowFunc = origNow })

	content := benchmarkLegTemplateJSON(t, true)
	provider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash",
		handler: func(int) (*ProviderResult, error) {
			return &ProviderResult{Content: content, TotalTokens: 42}, nil
		},
	}
	origGW := DefaultGateway()
	SetDefaultGateway(NewGateway(WithProviders(provider)))
	t.Cleanup(func() { SetDefaultGateway(origGW) })

	set, err := PrepareScenarioSearch(context.Background(), ScenarioSearchRequest{
		Prompt:          "benchmark prompt",
		Timezone:        "America/Chicago",
		IncludeLegPlans: true,
	})
	if err != nil {
		t.Fatalf("PrepareScenarioSearch failed: %v", err)
	}
	if set.LegPlanning == nil || set.LegPlanning.Status != "ok" {
		t.Fatalf("expected ok leg planning, got %+v", set.LegPlanning)
	}
	if set.LegPlanning.Planned != len(set.Scenarios) {
		t.Fatalf("planned %d of %d scenarios", set.LegPlanning.Planned, len(set.Scenarios))
	}
	for _, scenario := range set.Scenarios {
		if scenario.LegPlan == nil {
			t.Fatalf("scenario %s missing leg plan", scenario.ID)
		}
		if got := len(scenario.LegPlan.Legs); got != 8 {
			t.Fatalf("scenario %s expected 8 legs with a named stay, got %d", scenario.ID, got)
		}
	}

	// Without the flag the response shape is unchanged: no leg planning, no plans.
	plain, err := PrepareScenarioSearch(context.Background(), ScenarioSearchRequest{
		Prompt:   "benchmark prompt",
		Timezone: "America/Chicago",
	})
	if err != nil {
		t.Fatalf("PrepareScenarioSearch without leg plans failed: %v", err)
	}
	if plain.LegPlanning != nil {
		t.Fatalf("leg planning must be opt-in, got %+v", plain.LegPlanning)
	}
	for _, scenario := range plain.Scenarios {
		if scenario.LegPlan != nil {
			t.Fatalf("scenario %s should not carry a leg plan", scenario.ID)
		}
	}
}

type fixedGeocoder struct {
	place places.Place
}

func (f fixedGeocoder) Lookup(_ context.Context, query string) (places.Place, error) {
	p := f.place
	p.Query = query
	return p, nil
}

func TestLegPlan_FlagsAddressThatGeocodesOutsideTheNamedMetro(t *testing.T) {
	set := expandLegScenario(t, false)
	set.Origin = ResolvedScenarioHub{
		Query: "Chicago", Code: "CHI", City: "Chicago",
		Airports: []string{"ORD", "MDW"}, IANATimezone: "America/Chicago",
	}

	// A "Chicago" address that actually geocodes in Los Angeles must be surfaced, not
	// silently treated as a Chicago airport commute.
	la := places.Place{
		Point: places.Point{Lat: 34.0522, Lon: -118.2437},
		Class: "building", Type: "house", Addresstype: "house",
		HouseNumber: "100", Road: "Main Street", City: "Los Angeles",
	}
	planner := NewLegPlanner(LegPlannerOptions{
		Geocoder: fixedGeocoder{place: la},
		Now:      time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC),
	})
	plan, err := planner.Plan(context.Background(), set.Template, set.Scenarios[0], set.Origin, set.Destination)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	var flagged bool
	for _, note := range plan.Notes {
		if strings.Contains(note, "geocodes closest to") {
			flagged = true
		}
	}
	if !flagged {
		t.Fatalf("expected a mismatch note for an out-of-metro address, got %+v", plan.Notes)
	}
}

func TestLegPlan_PreservesLodgingToAnchorLegWhenUnresolved(t *testing.T) {
	set := expandLegScenario(t, true)
	plan := planScenario(t, set, LegPlannerOptions{Geocoder: &stubGeocoder{fail: true}})

	if got := len(plan.Legs); got != 8 {
		t.Fatalf("expected all 8 legs preserved even when geocoding fails, got %d: %v", got, legKinds(plan))
	}
	leg4 := plan.Legs[3]
	if leg4.Title != "lodging → anchor" {
		t.Fatalf("expected leg 4 to be lodging → anchor, got %q", leg4.Title)
	}
	if leg4.PricingStatus != LegPricingUnpriced || leg4.UnpricedReason != legUnpricedAddressNotResolved {
		t.Fatalf("expected unresolved unpriced leg 4, got %q/%q", leg4.PricingStatus, leg4.UnpricedReason)
	}
}

func TestLegPlan_ReturnLegUsesAnchorAirportChoices(t *testing.T) {
	geo := mapGeocoder{
		"home":    {DisplayName: "233 S Wacker Dr, Chicago", Point: places.Point{Lat: 41.8789, Lon: -87.6359}, Class: "building", Type: "house"},
		"lodging": {DisplayName: "JFK Hotel", Point: places.Point{Lat: 40.6450, Lon: -73.7800}, Class: "tourism", Type: "hotel"},
		"anchor":  {DisplayName: "Newark Office", Point: places.Point{Lat: 40.6920, Lon: -74.1700}, Class: "office", Type: "company"},
	}
	set := expandLegScenario(t, true)
	plan := planScenario(t, set, LegPlannerOptions{Geocoder: geo})

	arrivalGround := plan.Legs[2]
	if arrivalGround.From.AirportCode != "JFK" {
		t.Fatalf("expected arrival ground from JFK, got %q", arrivalGround.From.AirportCode)
	}
	returnGround := plan.Legs[5]
	if returnGround.To.AirportCode != "EWR" {
		t.Fatalf("expected return ground to EWR (anchored at meeting), got %q", returnGround.To.AirportCode)
	}
}

type mapGeocoder map[string]places.Place

func (m mapGeocoder) Lookup(_ context.Context, query string) (places.Place, error) {
	q := strings.ToLower(query)
	switch {
	case strings.Contains(q, "wacker"):
		p := m["home"]
		p.Query = query
		return p, nil
	case strings.Contains(q, "cedar"):
		p := m["lodging"]
		p.Query = query
		return p, nil
	default:
		p := m["anchor"]
		p.Query = query
		return p, nil
	}
}

func TestFlightWindow_LatestArrivalUsesDestinationTimezone(t *testing.T) {
	chiLoc := loadLocationOrUTC("America/Chicago")
	nycLoc := loadLocationOrUTC("America/New_York")

	w := flightWindow(ScenarioLegRule{
		TimeWindow:     "morning",
		LatestArrLocal: "15:00",
	}, "2026-12-10", chiLoc, nycLoc)

	if !strings.HasSuffix(w.EarliestISO, "-06:00") {
		t.Fatalf("expected departure EarliestISO in Chicago (-06:00), got %q", w.EarliestISO)
	}
	if !strings.HasSuffix(w.LatestArrivalISO, "T15:00:00-05:00") {
		t.Fatalf("expected LatestArrivalISO in New York (-05:00), got %q", w.LatestArrivalISO)
	}
}

type countingRates struct {
	calls int
}

func (c *countingRates) Rate(_ context.Context, _ stays.RateRequest) stays.Quote {
	c.calls++
	v := 250.0
	return stays.Quote{PricingStatus: stays.PricingPriced, NightlyUSD: &v, TotalUSD: &v}
}

func TestLegPlan_SkipsHotelRatesForResidentialLodging(t *testing.T) {
	geo := mapGeocoder{
		"home":    {DisplayName: "233 S Wacker Dr, Chicago", Point: places.Point{Lat: 41.8789, Lon: -87.6359}, Class: "building", Type: "house"},
		"lodging": {DisplayName: "The Cedar Apartments", Point: places.Point{Lat: 40.7447, Lon: -73.9485}, Class: "building", Type: "apartments"},
		"anchor":  {DisplayName: "350 5th Ave, New York", Point: places.Point{Lat: 40.7484, Lon: -73.9857}, Class: "building", Type: "office"},
	}
	rates := &countingRates{}
	set := expandLegScenario(t, true)
	plan := planScenario(t, set, LegPlannerOptions{Geocoder: geo, Rates: rates})

	if rates.calls != 0 {
		t.Fatalf("expected 0 hotel rate calls for apartment lodging, got %d", rates.calls)
	}
	if len(plan.Stays) != 1 {
		t.Fatalf("expected 1 stay span, got %d", len(plan.Stays))
	}
	if plan.Stays[0].ID != "stay-1" {
		t.Fatalf("expected stay ID stay-1, got %q", plan.Stays[0].ID)
	}
	if plan.Stays[0].PricingStatus != LegPricingUnpriced || plan.Stays[0].UnpricedReason != "non_hotel_lodging" {
		t.Fatalf("expected non_hotel_lodging, got %q/%q", plan.Stays[0].PricingStatus, plan.Stays[0].UnpricedReason)
	}
}

func TestExpandScenarioTemplate_ClearsOriginCopiedIntoLodging(t *testing.T) {
	tmpl := benchmarkLegTemplate(false)
	// Simulate a small local model mistakenly copying the home address into lodging.
	tmpl.Lodging = ScenarioLodgingSpec{
		Mentioned:     true,
		NameOrAddress: tmpl.Origin.Query,
		KindHint:      "unknown",
	}
	set, err := ExpandScenarioTemplate(&tmpl, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), ScenarioExpandOptions{})
	if err != nil {
		t.Fatalf("ExpandScenarioTemplate failed: %v", err)
	}
	if set.Template.Lodging.Mentioned || set.Template.Lodging.NameOrAddress != "" {
		t.Fatalf("expected origin-copied lodging to be cleared, got %+v", set.Template.Lodging)
	}
}

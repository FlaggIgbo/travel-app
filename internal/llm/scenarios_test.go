package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPrepareScenarioSearch_BenchmarkPromptExpandsIntoFourTrips(t *testing.T) {
	origNow := nowFunc
	nowFunc = func() time.Time {
		return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	}
	t.Cleanup(func() { nowFunc = origNow })

	benchmarkTemplateJSON := `{
		"origin": {"query": "Hyde Park, Chicago", "cityHint": "Chicago", "metroHint": ""},
		"destination": {"query": "Midtown, New York", "cityHint": "New York", "metroHint": ""},
		"lodging": {"mentioned": true, "nameOrAddress": "The Delmar Long Island City", "kindHint": "unknown"},
		"schedule": {
			"mode": "anchor_loop",
			"anchorYear": 2026,
			"anchorMonth": 12,
			"anchorDays": [28, 29, 30, 31],
			"outboundDayOffset": -1,
			"returnDayOffset": 0,
			"rangeStart": "",
			"rangeEnd": "",
			"frequency": ""
		},
		"anchorEvent": {
			"title": "meeting",
			"location": {"query": "Midtown, New York", "cityHint": "New York", "metroHint": ""},
			"startTimeLocal": "15:00",
			"endTimeLocal": "17:00",
			"timezoneHint": "EST"
		},
		"outbound": {
			"timeWindow": "late_evening",
			"preferredAirlines": ["American Airlines"],
			"carrierRequired": true,
			"carrierMentioned": true,
			"directOnly": false
		},
		"return": {
			"timeWindow": "after_anchor",
			"earliestDepLocal": "17:00",
			"preferredAirlines": [],
			"carrierRequired": false,
			"carrierMentioned": false,
			"directOnly": false
		},
		"traveler": {"passengers": 1, "cabinClass": "Economy", "carryOnBags": 1}
	}`

	provider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content:      benchmarkTemplateJSON,
				PromptTokens: 120,
				OutputTokens: 180,
				TotalTokens:  300,
			}, nil
		},
	}
	origGW := DefaultGateway()
	SetDefaultGateway(NewGateway(WithProviders(provider)))
	t.Cleanup(func() { SetDefaultGateway(origGW) })

	prompt := "Compare 4 trips from Hyde Park Chicago to Midtown NYC staying at The Delmar Long Island City. for i in [28, 29, 30, 31]: outbound Dec i-1 2026 late evening on American Airlines, meeting 3-5pm EST Dec i, return after."
	expanded, err := PrepareScenarioSearch(context.Background(), ScenarioSearchRequest{
		Prompt:   prompt,
		Timezone: "America/Chicago",
	})
	if err != nil {
		t.Fatalf("PrepareScenarioSearch failed: %v", err)
	}

	if expanded.Origin.Code != "CHI" || expanded.Origin.IANATimezone != "America/Chicago" {
		t.Fatalf("unexpected origin hub: %+v", expanded.Origin)
	}
	if expanded.Destination.Code != "NYC" || expanded.Destination.IANATimezone != "America/New_York" {
		t.Fatalf("unexpected destination hub: %+v", expanded.Destination)
	}
	if len(expanded.Scenarios) != 4 {
		t.Fatalf("expected 4 expanded scenarios, got %d", len(expanded.Scenarios))
	}

	wantPairs := []struct {
		out    string
		ret    string
		anchor string
	}{
		{"2026-12-27", "2026-12-28", "2026-12-28"},
		{"2026-12-28", "2026-12-29", "2026-12-29"},
		{"2026-12-29", "2026-12-30", "2026-12-30"},
		{"2026-12-30", "2026-12-31", "2026-12-31"},
	}

	for i, w := range wantPairs {
		sc := expanded.Scenarios[i]
		if sc.OutboundIntent.DepartureDate != w.out || sc.ReturnIntent.DepartureDate != w.ret || sc.AnchorDate != w.anchor {
			t.Fatalf("scenario %d dates = (%s -> %s, anchor %s), want (%s -> %s, anchor %s)",
				i, sc.OutboundIntent.DepartureDate, sc.ReturnIntent.DepartureDate, sc.AnchorDate, w.out, w.ret, w.anchor)
		}
		if len(sc.OutboundIntent.PreferredAirlines) != 1 || sc.OutboundIntent.PreferredAirlines[0] != "AA" {
			t.Fatalf("scenario %d expected outbound AA, got %v", i, sc.OutboundIntent.PreferredAirlines)
		}
		if len(sc.ReturnIntent.PreferredAirlines) != 0 {
			t.Fatalf("scenario %d expected unrestricted return airlines by default, got %v", i, sc.ReturnIntent.PreferredAirlines)
		}
		if sc.LodgingNights != 1 {
			t.Fatalf("scenario %d expected 1 lodging night, got %d", i, sc.LodgingNights)
		}
		wantStart := w.anchor + "T15:00:00-05:00"
		wantEnd := w.anchor + "T17:00:00-05:00"
		if sc.AnchorStartISO != wantStart || sc.AnchorEndISO != wantEnd {
			t.Fatalf("scenario %d anchor ISO = (%s, %s), want (%s, %s)", i, sc.AnchorStartISO, sc.AnchorEndISO, wantStart, wantEnd)
		}
	}

	if len(expanded.UniqueFlightLegs) != 8 {
		t.Fatalf("expected 8 unique directed flight legs across 4 date pairs, got %d", len(expanded.UniqueFlightLegs))
	}

	var hasReturnCarrierAssumption, hasLodgingAssumption bool
	for _, a := range expanded.Assumptions {
		if a.Field == "return.preferredAirlines" {
			hasReturnCarrierAssumption = true
		}
		if a.Field == "lodging" {
			hasLodgingAssumption = true
		}
	}
	if !hasReturnCarrierAssumption || !hasLodgingAssumption {
		t.Fatalf("expected both return-carrier and lodging assumptions, got %+v", expanded.Assumptions)
	}

	// Verify explicit returnCarrierPolicy override propagates AA to return legs.
	matched, err := PrepareScenarioSearch(context.Background(), ScenarioSearchRequest{
		Prompt:              prompt,
		Timezone:            "America/Chicago",
		ReturnCarrierPolicy: "match_outbound",
	})
	if err != nil {
		t.Fatalf("PrepareScenarioSearch match_outbound failed: %v", err)
	}
	for i, sc := range matched.Scenarios {
		if len(sc.ReturnIntent.PreferredAirlines) != 1 || sc.ReturnIntent.PreferredAirlines[0] != "AA" {
			t.Fatalf("scenario %d expected return AA under match_outbound, got %v", i, sc.ReturnIntent.PreferredAirlines)
		}
	}
}

func TestExpandScenarioTemplate_CrossYearAndInvalidCalendarDates(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	crossYear := &ScenarioTemplate{
		Origin:      ScenarioPlaceSpec{Query: "South Congress, Austin, TX"},
		Destination: ScenarioPlaceSpec{Query: "Back Bay, Boston, MA"},
		Schedule: ScenarioDateSpec{
			Mode:              "anchor_loop",
			AnchorYear:        2027,
			AnchorMonth:       1,
			AnchorDays:        []int{1, 2},
			OutboundDayOffset: -1,
			ReturnDayOffset:   0,
		},
		Traveler: ScenarioTraveler{Passengers: 1, CabinClass: "Economy"},
	}

	expanded, err := ExpandScenarioTemplate(crossYear, ref, ScenarioExpandOptions{})
	if err != nil {
		t.Fatalf("cross-year expansion failed: %v", err)
	}
	if expanded.Origin.Code != "AUS" || expanded.Destination.Code != "BOS" {
		t.Fatalf("expected AUS -> BOS via generic comma-segment lookup, got %s -> %s", expanded.Origin.Code, expanded.Destination.Code)
	}
	if expanded.Scenarios[0].OutboundIntent.DepartureDate != "2026-12-31" ||
		expanded.Scenarios[0].ReturnIntent.DepartureDate != "2027-01-01" {
		t.Fatalf("expected Jan 1 - 1 to roll back to 2026-12-31, got %s -> %s",
			expanded.Scenarios[0].OutboundIntent.DepartureDate,
			expanded.Scenarios[0].ReturnIntent.DepartureDate)
	}

	invalidFeb := &ScenarioTemplate{
		Origin:      ScenarioPlaceSpec{MetroHint: "AUS"},
		Destination: ScenarioPlaceSpec{MetroHint: "BOS"},
		Schedule: ScenarioDateSpec{
			Mode:        "anchor_loop",
			AnchorYear:  2027,
			AnchorMonth: 2,
			AnchorDays:  []int{28, 30},
		},
		Traveler: ScenarioTraveler{Passengers: 1, CabinClass: "Economy"},
	}
	_, err = ExpandScenarioTemplate(invalidFeb, ref, ScenarioExpandOptions{})
	var valErr *IntentValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected IntentValidationError for Feb 30, got %v", err)
	}
	if !strings.Contains(valErr.Message, "2027-02-30") {
		t.Fatalf("expected message mentioning 2027-02-30, got %q", valErr.Message)
	}
}

func TestExpandScenarioTemplate_RejectsUnboundedRecurringRangesPolitely(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	tmpl := &ScenarioTemplate{
		Origin:      ScenarioPlaceSpec{CityHint: "Seattle"},
		Destination: ScenarioPlaceSpec{CityHint: "Denver"},
		Schedule: ScenarioDateSpec{
			Mode:           "recurring",
			RangeStart:     "2027-01-01",
			RangeEnd:       "2027-12-31",
			Frequency:      "daily",
			TripLengthDays: 1,
		},
		Traveler: ScenarioTraveler{Passengers: 1, CabinClass: "Economy"},
	}

	_, err := ExpandScenarioTemplate(tmpl, ref, ScenarioExpandOptions{})
	var valErr *IntentValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected IntentValidationError for 365-day prompt, got %v", err)
	}
	if valErr.ClarificationQuestion == "" || !strings.Contains(valErr.Message, "365") {
		t.Fatalf("expected polite cap clarification mentioning 365 scenarios, got %+v", valErr)
	}

	yearOnly := &ScenarioTemplate{
		Origin:      ScenarioPlaceSpec{CityHint: "Seattle"},
		Destination: ScenarioPlaceSpec{CityHint: "Denver"},
		Schedule: ScenarioDateSpec{
			Mode:       "recurring",
			AnchorYear: 2027,
			Frequency:  "daily",
		},
		Traveler: ScenarioTraveler{Passengers: 1, CabinClass: "Economy"},
	}
	_, err = ExpandScenarioTemplate(yearOnly, ref, ScenarioExpandOptions{})
	if !errors.As(err, &valErr) || !strings.Contains(valErr.Message, "365") {
		t.Fatalf("expected 365-day cap rejection for year-only recurring schedule, got %v", err)
	}
}

func TestNormalizeScenarioTemplate_CoercesLoopScheduleMode(t *testing.T) {
	tmpl := &ScenarioTemplate{
		Schedule: ScenarioDateSpec{
			Mode:              "explicit_pairs",
			AnchorYear:        2027,
			AnchorMonth:       1,
			AnchorDays:        []int{1, 2},
			OutboundDayOffset: -1,
		},
	}
	normalizeScenarioTemplate(tmpl, "test prompt")
	if tmpl.Schedule.Mode != "anchor_loop" {
		t.Fatalf("expected anchor_loop normalization when anchorMonth+anchorDays present, got %q", tmpl.Schedule.Mode)
	}
}

func TestExpandScenarioTemplate_DeduplicatesSharedFlightLegs(t *testing.T) {
	ref := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	tmpl := &ScenarioTemplate{
		Origin:      ScenarioPlaceSpec{MetroHint: "DEN"},
		Destination: ScenarioPlaceSpec{MetroHint: "SFO"},
		Schedule: ScenarioDateSpec{
			Mode: "explicit_pairs",
			ExplicitPairs: []ScenarioDatePair{
				{OutboundDate: "2027-01-10", ReturnDate: "2027-01-12"},
				{OutboundDate: "2027-01-10", ReturnDate: "2027-01-13"},
			},
		},
		Traveler: ScenarioTraveler{Passengers: 1, CabinClass: "Economy"},
	}

	expanded, err := ExpandScenarioTemplate(tmpl, ref, ScenarioExpandOptions{})
	if err != nil {
		t.Fatalf("explicit pairs expansion failed: %v", err)
	}
	// Outbound 2027-01-10 DEN->SFO appears twice, plus two distinct returns = 3 unique legs.
	if len(expanded.UniqueFlightLegs) != 3 {
		t.Fatalf("expected 3 unique legs, got %d", len(expanded.UniqueFlightLegs))
	}
}

func TestParseScenarioPrompt_CacheHitAndFailClosedOnStoreError(t *testing.T) {
	origNow := nowFunc
	nowFunc = func() time.Time {
		return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	}
	t.Cleanup(func() { nowFunc = origNow })

	cachedTmpl := ScenarioTemplate{
		Origin:      ScenarioPlaceSpec{MetroHint: "SFO"},
		Destination: ScenarioPlaceSpec{MetroHint: "LAX"},
		Schedule: ScenarioDateSpec{
			Mode:          "explicit_pairs",
			ExplicitPairs: []ScenarioDatePair{{OutboundDate: "2027-02-01", ReturnDate: "2027-02-03"}},
		},
		Traveler: ScenarioTraveler{Passengers: 1, CabinClass: "Economy"},
	}
	rawCached, _ := json.Marshal(cachedTmpl)

	kv := newTestMemoryKV()
	cacheKey := scenarioReadingCacheKey("SFO to LAX Feb 1 to 3", "2026-12-25", "UTC")
	kv.data[cacheKey] = string(rawCached)
	ctx := WithKVStore(context.Background(), kv)
	// No working LLM provider needed when cache hits.
	origGW := DefaultGateway()
	SetDefaultGateway(NewGateway(WithProviders()))
	t.Cleanup(func() { SetDefaultGateway(origGW) })

	got, err := ParseScenarioPrompt(ctx, "SFO to LAX Feb 1 to 3")
	if err != nil {
		t.Fatalf("expected cache hit to succeed, got: %v", err)
	}
	if got.Origin.MetroHint != "SFO" || got.Destination.MetroHint != "LAX" {
		t.Fatalf("unexpected cached template: %+v", got)
	}

	errKV := newTestMemoryKV()
	errKV.failErr = errors.New("valkey timeout")
	_, err = ParseScenarioPrompt(WithKVStore(context.Background(), errKV), "SFO to LAX Feb 1 to 3")
	if !errors.Is(err, ErrCacheUnavailable) {
		t.Fatalf("expected ErrCacheUnavailable when KV read fails, got: %v", err)
	}
}

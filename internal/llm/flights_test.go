package llm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBuildKayakSearchURLWithOptions_Bags(t *testing.T) {
	got := BuildKayakSearchURLWithOptions(KayakSearchOptions{
		Origin:        "LGA",
		Destination:   "MDW",
		DepartureDate: "2026-12-19",
		AirlineCode:   "WN",
		NonstopOnly:   true,
		CarryOnBags:   1,
		CheckedBags:   1,
	})
	want := "https://www.kayak.com/flights/LGA-MDW/2026-12-19?sort=bestflight_a&fs=airlines%3D~WN%3Bstops%3D0%3Bbfc%3D1%3Bcfc%3D1"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExecuteLLMFlightSearchWithSearcher_PropagatesBagsToKayakURL(t *testing.T) {
	depDate := time.Now().AddDate(0, 2, 0).Format("2006-01-02")
	resp, err := ExecuteLLMFlightSearchWithSearcher(context.Background(), LLMSearchRequest{
		Origin:        "LGA",
		Destination:   "MDW",
		DepartureDate: depDate,
		CarryOnBags:   intPtr(1),
		CheckedBags:   intPtr(2),
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(resp.PartnerURL, "bfc%3D2%3Bcfc%3D1") {
		t.Fatalf("expected PartnerURL to include bfc=2;cfc=1, got %q", resp.PartnerURL)
	}
	if len(resp.Results) == 0 {
		t.Fatal("expected route directory results")
	}
	if !strings.Contains(resp.Results[0].PartnerURL, "bfc%3D2%3Bcfc%3D1") {
		t.Fatalf("expected result PartnerURL to include bfc=2;cfc=1, got %q", resp.Results[0].PartnerURL)
	}
}

func TestExecuteLLMFlightSearchWithSearcher_AISearchRespectsOneWay(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OLLAMA_API_KEY", "")
	depDate := time.Now().AddDate(0, 2, 0).Format("2006-01-02")

	resp, err := ExecuteLLMFlightSearchWithSearcher(context.Background(), LLMSearchRequest{
		Prompt:        "flights from NYC to ORD on " + depDate,
		Origin:        "NYC",
		Destination:   "ORD",
		DepartureDate: depDate,
		TripType:      "oneway",
		Passengers:    1,
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.QueryIntent.TripType != "oneway" || resp.QueryIntent.ReturnDate != "" {
		t.Fatalf("expected oneway with empty returnDate, got tripType=%q returnDate=%q", resp.QueryIntent.TripType, resp.QueryIntent.ReturnDate)
	}
	if strings.Contains(resp.PartnerURL, "/"+depDate+"/") {
		t.Fatalf("expected one-way KAYAK URL without return date, got %q", resp.PartnerURL)
	}

	// Also verify when TripType is omitted, DepartureDate set, ReturnDate empty, and prompt doesn't mention round-trip.
	respImplicit, err := ExecuteLLMFlightSearchWithSearcher(context.Background(), LLMSearchRequest{
		Prompt:        "flights from NYC to ORD on " + depDate,
		Origin:        "NYC",
		Destination:   "ORD",
		DepartureDate: depDate,
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if respImplicit.QueryIntent.TripType != "oneway" || respImplicit.QueryIntent.ReturnDate != "" {
		t.Fatalf("expected implicit oneway with empty returnDate, got tripType=%q returnDate=%q", respImplicit.QueryIntent.TripType, respImplicit.QueryIntent.ReturnDate)
	}
}

func TestRankAndExplainWithLLM_HandlesUnknownStopsAndAirline(t *testing.T) {
	intent := &FlightSearchIntent{Origin: "NYC", Destination: "ORD", DepartureDate: "2026-12-19"}
	resp, err := RankAndExplainWithLLM(context.Background(), intent, []FlightResult{{
		Airline:  "Airline",
		Stops:    -1,
		Price:    178.5,
		Currency: "GBP",
	}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(resp.Reasoning, "-1") || strings.Contains(resp.Reasoning, "on Airline") || strings.Contains(resp.Reasoning, "nonstop") {
		t.Fatalf("unexpected reasoning for unknown airline/stops: %q", resp.Reasoning)
	}
	if !strings.Contains(resp.Reasoning, "178 GBP") {
		t.Fatalf("expected price & currency in reasoning, got %q", resp.Reasoning)
	}
}

type testMemoryKV struct {
	data    map[string]string
	ttls    map[string]time.Duration
	failErr error
}

func newTestMemoryKV() *testMemoryKV {
	return &testMemoryKV{
		data: make(map[string]string),
		ttls: make(map[string]time.Duration),
	}
}

func (m *testMemoryKV) GetValue(key string) (string, error) {
	if m.failErr != nil {
		return "", m.failErr
	}
	return m.data[key], nil
}

func (m *testMemoryKV) SetValue(key, value string, ttl time.Duration) error {
	if m.failErr != nil {
		return m.failErr
	}
	m.data[key] = value
	m.ttls[key] = ttl
	return nil
}

func TestParseNaturalLanguagePrompt_SearchReadingCache(t *testing.T) {
	origGw := DefaultGateway()
	origNow := nowFunc
	t.Cleanup(func() {
		SetDefaultGateway(origGw)
		nowFunc = origNow
	})

	nowFunc = func() time.Time {
		return time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	}

	calls := 0
	mockProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			calls++
			return &ProviderResult{
				Content: `{"origin":"NYC","destination":"PAR","departureDate":"2027-01-01","cabinClass":"Economy","tripType":"oneway","maxPrice":700,"directOnly":true,"carryOnBags":1,"checkedBags":1}`,
			}, nil
		},
	}
	SetDefaultGateway(NewGateway(WithProviders(mockProvider)))

	kv := newTestMemoryKV()
	ctx := WithUserTimezone(WithKVStore(context.Background(), kv), "America/Chicago")

	prompt := "nonstop flights from NYC to Paris next Friday under $700 with 1 checked bag"
	intent1, err := ParseNaturalLanguagePrompt(ctx, prompt)
	if err != nil {
		t.Fatalf("unexpected error parsing prompt: %v", err)
	}
	if intent1.Origin != "NYC" || intent1.Destination != "PAR" {
		t.Fatalf("unexpected route: %s -> %s", intent1.Origin, intent1.Destination)
	}
	if intent1.MaxPrice != 700 || intent1.CheckedBags != 1 || intent1.CarryOnBags != 1 {
		t.Fatalf("expected budget and bags to be parsed, got maxPrice=%v carryOn=%d checked=%d", intent1.MaxPrice, intent1.CarryOnBags, intent1.CheckedBags)
	}

	// Verify key was saved with 60s TTL and scoped to the local calendar date + timezone.
	cacheKey := searchReadingCacheKey(prompt, "2026-12-25", "America/Chicago")
	val, ok := kv.data[cacheKey]
	if !ok || val == "" {
		t.Fatalf("expected key %s to be set in KVStore", cacheKey)
	}
	if kv.ttls[cacheKey] != 60*time.Second {
		t.Fatalf("expected 60s TTL for search readings, got %v", kv.ttls[cacheKey])
	}

	// Mutate cached value to prove subsequent call on the same day reads from KVStore.
	mutated := *intent1
	mutated.CabinClass = "CachedFirst"
	raw, _ := json.Marshal(mutated)
	kv.data[cacheKey] = string(raw)

	intent2, err := ParseNaturalLanguagePrompt(ctx, prompt)
	if err != nil {
		t.Fatalf("unexpected error on cached prompt lookup: %v", err)
	}
	if intent2.CabinClass != "CachedFirst" {
		t.Fatalf("expected cached intent to return 'CachedFirst', got %q", intent2.CabinClass)
	}
	if calls != 1 {
		t.Fatalf("expected provider to be called once before cache hit, got %d", calls)
	}

	// Advancing the local date must bypass the previous day's cache key so relative dates ("next Friday") stay fresh.
	nowFunc = func() time.Time {
		return time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	}
	intent3, err := ParseNaturalLanguagePrompt(ctx, prompt)
	if err != nil {
		t.Fatalf("unexpected error after date rollover: %v", err)
	}
	if intent3.CabinClass == "CachedFirst" || calls != 2 {
		t.Fatalf("expected cache miss on new calendar day, got cabin=%q calls=%d", intent3.CabinClass, calls)
	}

	// When the shared cache/Valkey fails, a typed ErrCacheUnavailable is returned
	// so the API layer can answer 503 instead of failing open.
	kv.failErr = errors.New("connection refused")
	_, err = ParseNaturalLanguagePrompt(ctx, prompt)
	if err == nil || !errors.Is(err, ErrCacheUnavailable) {
		t.Fatalf("expected ErrCacheUnavailable, got %v", err)
	}
}

func TestBuildFlightSearchSystemPrompt_IncludesReferenceDateAndNoFabricationRule(t *testing.T) {
	ref := time.Date(2026, 12, 25, 9, 30, 0, 0, time.UTC)
	prompt := buildFlightSearchSystemPrompt(ref, "America/Chicago")
	if !strings.Contains(prompt, "2026-12-25 (Friday) in America/Chicago") {
		t.Fatalf("expected reference date and timezone in system prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Tomorrow: 2026-12-26 (Saturday)") {
		t.Fatalf("expected tomorrow calendar anchor in system prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "In two weeks (+14d): 2027-01-08") {
		t.Fatalf("expected +14d calendar anchor in system prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "NEVER invent or guess") {
		t.Fatalf("expected no-fabrication rule in system prompt")
	}
}

func TestFlightSearchIntentSchema_HasEnumsAndNoMissingFields(t *testing.T) {
	if _, hasMissing := flightSearchIntentSchema.Properties["missingFields"]; hasMissing {
		t.Fatalf("expected missingFields to be computed deterministically in Go rather than in LLM schema")
	}
	for _, field := range []string{"cabinClass", "tripType", "dateMode"} {
		prop, ok := flightSearchIntentSchema.Properties[field]
		if !ok || len(prop.Enum) == 0 {
			t.Fatalf("expected %s to define Enum constraints in flightSearchIntentSchema", field)
		}
	}
}

func TestNormalizeFlightSearchIntent_GuardsAndDeterministicFields(t *testing.T) {
	// 1. Clamps invalid tripType ("nonstop" or leaked prose), strips hallucinated returnDate
	//    on one-way prompts, and resolves airline names/aliases to 2-letter IATA codes.
	intent := &FlightSearchIntent{
		Origin:            "sfo",
		Destination:       "sin",
		DepartureDate:     "2027-04-01",
		ReturnDate:        "2027-04-08",
		TripType:          "nonstop",
		PreferredAirlines: []string{"Singapore Airlines", "SIA", "AK", "United"},
		MissingFields:     []string{"maxPrice", "carryOnBags"}, // noisy LLM output must be replaced
	}
	normalizeFlightSearchIntent(intent, "First class nonstop from SFO to Singapore on 2027-04-01 on Singapore Airlines")

	if intent.TripType != "oneway" || intent.ReturnDate != "" {
		t.Fatalf("expected invalid tripType clamped to oneway and hallucinated returnDate stripped, got tripType=%q returnDate=%q", intent.TripType, intent.ReturnDate)
	}
	wantAirlines := []string{"SQ", "AS", "UA"}
	if len(intent.PreferredAirlines) != len(wantAirlines) {
		t.Fatalf("expected normalized airlines %v, got %v", wantAirlines, intent.PreferredAirlines)
	}
	for i, want := range wantAirlines {
		if intent.PreferredAirlines[i] != want {
			t.Fatalf("preferredAirlines[%d] = %q, want %q", i, intent.PreferredAirlines[i], want)
		}
	}
	if len(intent.MissingFields) != 0 {
		t.Fatalf("expected empty missingFields for complete one-way intent, got %v", intent.MissingFields)
	}

	// 2. Preserves returnDate when the prompt has an explicit round-trip / date-range cue,
	//    and computes missingFields deterministically when required fields are omitted.
	rt := &FlightSearchIntent{
		Origin:        "BOS",
		Destination:   "LHR",
		DepartureDate: "2027-01-10",
		TripType:      "roundtrip",
	}
	normalizeFlightSearchIntent(rt, "Round-trip from Boston to London leaving January 10, 2027")
	if len(rt.MissingFields) != 1 || rt.MissingFields[0] != "returnDate" {
		t.Fatalf("expected missingFields=[returnDate], got %v", rt.MissingFields)
	}
}

func TestParseNaturalLanguagePrompt_NoSilentDefaultsWhenFieldsOmitted(t *testing.T) {
	origGw := DefaultGateway()
	t.Cleanup(func() { SetDefaultGateway(origGw) })

	mockProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content: `{"origin":"","destination":"TYO","departureDate":"","cabinClass":"","tripType":"","flexibleDates":true,"dateMode":"flexible","missingFields":["origin","departureDate"]}`,
			}, nil
		},
	}
	SetDefaultGateway(NewGateway(WithProviders(mockProvider)))

	intent, err := ParseNaturalLanguagePrompt(context.Background(), "Find best dates to Tokyo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if intent.Origin != "" {
		t.Fatalf("expected empty origin instead of silent JFK default, got %q", intent.Origin)
	}
	if intent.DepartureDate != "" || intent.ReturnDate != "" {
		t.Fatalf("expected empty dates instead of +1 month default, got dep=%q ret=%q", intent.DepartureDate, intent.ReturnDate)
	}
	if !intent.FlexibleDates || intent.DateMode != "flexible" {
		t.Fatalf("expected flexible date mode, got flexible=%v mode=%q", intent.FlexibleDates, intent.DateMode)
	}
}

type stubFlightSearcher struct {
	results []FlightResult
	err     error
}

func (s *stubFlightSearcher) Search(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
	return s.results, s.err
}

func TestFetchFlightCandidates_NeverSynthesizesFakePrices(t *testing.T) {
	intent := &FlightSearchIntent{
		Origin:              "JFK",
		OriginAirports:      []string{"JFK"},
		Destination:         "LHR",
		DestinationAirports: []string{"LHR"},
		DepartureDate:       "2027-02-15",
		CabinClass:          "Economy",
		Passengers:          1,
	}

	// Without a live searcher, route directory results must have zero synthetic price and valid KAYAK links.
	outcome := FetchFlightCandidates(context.Background(), intent, nil)
	if outcome.Source != "route_directory" && outcome.Source != "not_connected" {
		t.Fatalf("unexpected source without searcher: %q", outcome.Source)
	}
	if !strings.HasPrefix(outcome.PartnerURL, "https://www.kayak.com/flights/JFK-LHR/2027-02-15") {
		t.Fatalf("expected KAYAK backup link, got %q", outcome.PartnerURL)
	}
	for _, r := range outcome.Candidates {
		if r.Price != 0 {
			t.Fatalf("expected zero synthetic price on route directory fallback, got %v on %s", r.Price, r.ID)
		}
	}

	// With a live searcher returning offers, those live offers are returned directly.
	live := &stubFlightSearcher{
		results: []FlightResult{{
			ID:       "fc-1",
			Airline:  "British Airways",
			Price:    640,
			Currency: "USD",
		}},
	}
	liveOutcome := FetchFlightCandidates(context.Background(), intent, live)
	if liveOutcome.Source != "flightclaw" || len(liveOutcome.Candidates) != 1 || liveOutcome.Candidates[0].ID != "fc-1" {
		t.Fatalf("expected live flightclaw offer, got %+v", liveOutcome)
	}
}

func TestFetchFlightCandidates_SanitizesUpstreamErrors(t *testing.T) {
	intent := &FlightSearchIntent{
		Origin:              "JFK",
		OriginAirports:      []string{"JFK"},
		Destination:         "LHR",
		DestinationAirports: []string{"LHR"},
		DepartureDate:       "2027-02-15",
		CabinClass:          "Economy",
		Passengers:          1,
	}

	t.Run("timeout error renders user-friendly message without leaking internal URL", func(t *testing.T) {
		timeoutErr := &urlErrorStub{
			op:  "Post",
			url: "https://mcp.flightclaw.com/mcp",
			err: context.DeadlineExceeded,
		}
		outcome := FetchFlightCandidates(context.Background(), intent, &stubFlightSearcher{
			err: errors.Join(errors.New("MCP search_flights failed"), timeoutErr),
		})
		if outcome.Source != "flightclaw_error" {
			t.Fatalf("expected source flightclaw_error, got %q", outcome.Source)
		}
		if !strings.Contains(outcome.SourceNote, "timed out") {
			t.Fatalf("expected timeout note, got %q", outcome.SourceNote)
		}
		for _, leaked := range []string{"mcp.flightclaw.com", "context deadline exceeded", "MCP search_flights failed"} {
			if strings.Contains(outcome.SourceNote, leaked) {
				t.Fatalf("sourceNote leaked internal detail %q: %q", leaked, outcome.SourceNote)
			}
		}
	})

	t.Run("non-timeout upstream error renders clean unavailability note", func(t *testing.T) {
		outcome := FetchFlightCandidates(context.Background(), intent, &stubFlightSearcher{
			err: errors.New(`MCP search_flights failed: Post "https://mcp.flightclaw.com/mcp": dial tcp: connection refused`),
		})
		if outcome.Source != "flightclaw_error" {
			t.Fatalf("expected source flightclaw_error, got %q", outcome.Source)
		}
		if !strings.Contains(outcome.SourceNote, "temporarily unavailable") {
			t.Fatalf("expected clean unavailability note, got %q", outcome.SourceNote)
		}
		for _, leaked := range []string{"mcp.flightclaw.com", "dial tcp", "MCP search_flights failed"} {
			if strings.Contains(outcome.SourceNote, leaked) {
				t.Fatalf("sourceNote leaked internal detail %q: %q", leaked, outcome.SourceNote)
			}
		}
	})
}

type urlErrorStub struct {
	op  string
	url string
	err error
}

func (e *urlErrorStub) Error() string   { return e.op + ` "` + e.url + `": ` + e.err.Error() }
func (e *urlErrorStub) Unwrap() error   { return e.err }
func (e *urlErrorStub) Timeout() bool   { return errors.Is(e.err, context.DeadlineExceeded) }

func TestExecuteLLMFlightSearchWithSearcher_RoundTripRouteDirectoryIncludesReturnLeg(t *testing.T) {
	depDate := time.Now().AddDate(0, 2, 0).Format("2006-01-02")
	retDate := time.Now().AddDate(0, 2, 7).Format("2006-01-02")

	resp, err := ExecuteLLMFlightSearchWithSearcher(context.Background(), LLMSearchRequest{
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureDate: depDate,
		ReturnDate:    retDate,
		TripType:      "roundtrip",
		Passengers:    1,
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Results) == 0 {
		t.Fatal("expected route directory results for JFK-LHR")
	}
	r := resp.Results[0]
	if len(r.Legs) != 2 {
		t.Fatalf("expected 2 legs on round-trip route_directory result, got %d", len(r.Legs))
	}
	if r.Legs[0].Origin != "JFK" || r.Legs[0].Destination != "LHR" || r.Legs[0].DepartureDate != depDate {
		t.Fatalf("unexpected outbound leg: %+v", r.Legs[0])
	}
	if r.Legs[1].Origin != "LHR" || r.Legs[1].Destination != "JFK" || r.Legs[1].DepartureDate != retDate {
		t.Fatalf("unexpected return leg: %+v", r.Legs[1])
	}
}

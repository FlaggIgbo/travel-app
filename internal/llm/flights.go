package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/url"
	"regexp"
	"strings"
	"time"

	"travel-app/internal/traveldata"
)

// KVStore defines key-value caching operations used by LLM flight search pipelines.
type KVStore interface {
	GetValue(key string) (string, error)
	SetValue(key, value string, ttl time.Duration) error
}

type kvStoreContextKey struct{}

// WithKVStore attaches a KVStore (e.g. Valkey) to the context for prompt and search caching.
func WithKVStore(ctx context.Context, kv KVStore) context.Context {
	return context.WithValue(ctx, kvStoreContextKey{}, kv)
}

func kvStoreFromContext(ctx context.Context) KVStore {
	if ctx == nil {
		return nil
	}
	if kv, ok := ctx.Value(kvStoreContextKey{}).(KVStore); ok && kv != nil {
		return kv
	}
	return nil
}

const (
	searchReadingCachePrefix = "search_reading:"
	searchReadingCacheTTL    = 60 * time.Second
)

// nowFunc allows tests to pin the current clock for deterministic relative-date prompts and cache keys.
var nowFunc = time.Now

type userTimezoneContextKey struct{}

// WithUserTimezone attaches an IANA timezone name (e.g. "America/Chicago") to ctx so
// relative-date prompts ("next Friday") resolve in the user's local calendar day.
func WithUserTimezone(ctx context.Context, tz string) context.Context {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return ctx
	}
	return context.WithValue(ctx, userTimezoneContextKey{}, tz)
}

func userTimezoneFromContext(ctx context.Context) (*time.Location, string) {
	if ctx != nil {
		if tz, ok := ctx.Value(userTimezoneContextKey{}).(string); ok && tz != "" {
			if loc, err := time.LoadLocation(tz); err == nil {
				return loc, tz
			}
		}
	}
	return time.UTC, "UTC"
}

func searchReadingCacheKey(prompt, localDate, tzName string) string {
	clean := strings.ToLower(strings.TrimSpace(prompt))
	keyInput := strings.Join([]string{localDate, tzName, clean}, "|")
	sum := sha256.Sum256([]byte(keyInput))
	return searchReadingCachePrefix + hex.EncodeToString(sum[:12])
}

// FlightResult represents a single flight offer.
type FlightResult struct {
	ID                      string   `json:"id"`
	Airline                 string   `json:"airline"`
	AirlineCode             string   `json:"airlineCode"`
	FlightNumber            string   `json:"flightNumber"`
	Origin                  string   `json:"origin"`
	OriginCity              string   `json:"originCity"`
	Destination             string   `json:"destination"`
	DestinationCity         string   `json:"destinationCity"`
	DepartureTime           string   `json:"departureTime"`
	ArrivalTime             string   `json:"arrivalTime"`
	Duration                string   `json:"duration"`
	Stops                   int      `json:"stops"` // 0 = nonstop / direct
	StopAirports            []string `json:"stopAirports,omitempty"`
	Price                   float64  `json:"price"`
	Currency                string   `json:"currency"`
	CabinClass              string   `json:"cabinClass"`
	BookingLink             string   `json:"bookingLink"`
	PartnerURL              string   `json:"partnerUrl"`
	LLMRecommendationReason string   `json:"llmRecommendationReason"`
	Tags                    []string `json:"tags"` // "Cheapest", "Best", "Quickest", "AI Pick"
}

// FlightSearchIntent captures structured criteria extracted from natural language prompts.
type FlightSearchIntent struct {
	Origin              string   `json:"origin"`
	OriginCity          string   `json:"originCity,omitempty"`
	OriginAirports      []string `json:"originAirports,omitempty"`
	Destination         string   `json:"destination"`
	DestinationCity     string   `json:"destinationCity,omitempty"`
	DestinationAirports []string `json:"destinationAirports,omitempty"`
	DepartureDate       string   `json:"departureDate"`
	ReturnDate          string   `json:"returnDate,omitempty"`
	CabinClass          string   `json:"cabinClass"`
	TripType            string   `json:"tripType"` // "roundtrip", "oneway"
	MaxPrice            float64  `json:"maxPrice,omitempty"`
	DirectOnly          bool     `json:"directOnly"`
	Passengers          int      `json:"passengers,omitempty"`
	CarryOnBags         int      `json:"carryOnBags,omitempty"`
	CheckedBags         int      `json:"checkedBags,omitempty"`
	PreferredAirlines   []string `json:"preferredAirlines,omitempty"`
	MaxStops            int      `json:"maxStops,omitempty"`
	FlexibleDates       bool     `json:"flexibleDates"`
	DateMode            string   `json:"dateMode,omitempty"` // "exact", "flexible"
	MissingFields       []string `json:"missingFields,omitempty"`
	RawPrompt           string   `json:"rawPrompt"`
}

// LLMSearchRequest is the input payload for an AI flight search.
type LLMSearchRequest struct {
	ChatSessionID string  `json:"chatSessionId,omitempty"`
	Prompt        string  `json:"prompt"`
	Timezone      string  `json:"timezone,omitempty"`
	Origin        string  `json:"origin,omitempty"`
	Destination   string  `json:"destination,omitempty"`
	DepartureDate string  `json:"departureDate,omitempty"`
	ReturnDate    string  `json:"returnDate,omitempty"`
	TripType      string  `json:"tripType,omitempty"`
	CabinClass    string  `json:"cabinClass,omitempty"`
	MaxPrice      float64 `json:"maxPrice,omitempty"`
	DirectOnly    bool    `json:"directOnly,omitempty"`
	Passengers    int     `json:"passengers,omitempty"`
	CarryOnBags   int     `json:"carryOnBags,omitempty"`
	CheckedBags   int     `json:"checkedBags,omitempty"`
}

// LLMSearchResponse contains structured results, LLM reasoning, and suggested follow-ups.
type LLMSearchResponse struct {
	QueryIntent        FlightSearchIntent `json:"queryIntent"`
	Results            []FlightResult     `json:"results"`
	Summary            string             `json:"summary"`
	Reasoning          string             `json:"reasoning"`
	SuggestedFollowUps []string           `json:"suggestedFollowUps"`
	Source             string             `json:"source,omitempty"`
	SourceNote         string             `json:"sourceNote,omitempty"`
	PartnerURL         string             `json:"partnerUrl,omitempty"`
}

// ErrSearcherUnauthorized indicates the user's live flight provider token is expired or revoked.
var ErrSearcherUnauthorized = errors.New("flight searcher unauthorized")

// ErrCacheUnavailable indicates the shared Valkey cache could not be reached, so
// request budgets and cached readings could not be enforced.
var ErrCacheUnavailable = errors.New("search cache unavailable")

// ErrLLMUnavailable indicates the LLM gateway could not reach any configured provider
// (network error, timeout, rate limit, or no provider configured).
var ErrLLMUnavailable = errors.New("llm provider unavailable")

// ErrLLMInvalidOutput indicates the LLM provider responded, but its output could not
// be parsed into the expected structured schema even after a bounded repair attempt.
var ErrLLMInvalidOutput = errors.New("llm returned invalid structured output")

// FlightSearcher fetches live flight candidates for a parsed search intent.
type FlightSearcher interface {
	Search(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error)
}

// ----------------------------------------------------------------------
// LLM Pipeline Schema & Prompt Parsing
// ----------------------------------------------------------------------

const (
	// flightParseAttemptTimeout bounds a single provider attempt when parsing a search prompt.
	flightParseAttemptTimeout = 20 * time.Second
	// flightParseBudget bounds all attempts + retries before falling back to heuristics.
	flightParseBudget = 45 * time.Second
)

func buildFlightSearchCalendar(refTime time.Time, tzName string) string {
	tomorrow := refTime.AddDate(0, 0, 1)
	daysUntilSat := (int(time.Saturday) - int(refTime.Weekday()) + 7) % 7
	weekendSat := refTime.AddDate(0, 0, daysUntilSat)
	weekendSun := weekendSat.AddDate(0, 0, 1)

	next7 := make([]string, 0, 7)
	for i := 1; i <= 7; i++ {
		d := refTime.AddDate(0, 0, i)
		next7 = append(next7, fmt.Sprintf("%s=%s", d.Weekday().String()[:3], d.Format("2006-01-02")))
	}
	inTwoWeeks := refTime.AddDate(0, 0, 14)

	return fmt.Sprintf(
		"Reference date: Today is %s (%s) in %s.\nCalendar:\n- Tomorrow: %s (%s)\n- This weekend: %s (Sat) to %s (Sun)\n- Next 7 days: %s\n- In two weeks (+14d): %s",
		refTime.Format("2006-01-02"), refTime.Weekday().String(), tzName,
		tomorrow.Format("2006-01-02"), tomorrow.Weekday().String(),
		weekendSat.Format("2006-01-02"), weekendSun.Format("2006-01-02"),
		strings.Join(next7, ", "),
		inTwoWeeks.Format("2006-01-02"),
	)
}

func buildFlightSearchSystemPrompt(refTime time.Time, tzName string) string {
	cal := buildFlightSearchCalendar(refTime, tzName)
	daysUntilWed := (int(time.Wednesday) - int(refTime.Weekday()) + 7) % 7
	if daysUntilWed == 0 {
		daysUntilWed = 7
	}
	nextWed := refTime.AddDate(0, 0, daysUntilWed)

	return fmt.Sprintf(`You parse natural language flight search queries into structured JSON.
%s

Rules:
- Return ONLY valid JSON matching the schema. Use "" for unknown strings, 0 for unknown numbers, false for unknown booleans, [] for unknown arrays.
- NEVER invent or guess missing origin, destination, departureDate, or returnDate. Leave omitted fields as "".
- Put 3-letter IATA airport/metro codes in origin and destination (e.g. NYC, JFK, LHR, SFO, ORD, TYO, PAR), and city names in originCity / destinationCity.
- Resolve relative dates ("tomorrow", "next Tuesday", "next Friday", "this weekend", "in two weeks", "for N days") strictly using the Calendar above and output YYYY-MM-DD.
- Nonstop / direct: if the user says "nonstop" or "direct", set directOnly=true (never put "nonstop" in tripType).
- Bags: extract carryOnBags and checkedBags as integers whenever mentioned (e.g. "1 checked bag and 1 carry-on" -> checkedBags=1, carryOnBags=1).
- Flexible dates: if the user asks for "best", "cheapest", or "flexible" dates without a concrete date, set flexibleDates=true, dateMode="flexible", and leave departureDate="". Otherwise dateMode="exact".
- Trip type: "roundtrip" ONLY if the user mentions round-trip, return, a date range, or a trip duration ("for 7 days"); otherwise "oneway" with returnDate="".
- Extract maxPrice (USD), passengers, maxStops (only for flight stops/layovers, never trip days), cabinClass, and preferredAirlines (airline names or 2-letter IATA codes).

Examples:
User: "Nonstop Denver to Madrid next Wednesday under $850 with 1 checked bag and 1 carry-on on Iberia"
JSON: {"origin":"DEN","originCity":"Denver","destination":"MAD","destinationCity":"Madrid","departureDate":"%s","returnDate":"","cabinClass":"","tripType":"oneway","maxPrice":850,"directOnly":true,"passengers":0,"carryOnBags":1,"checkedBags":1,"preferredAirlines":["IB"],"maxStops":0,"flexibleDates":false,"dateMode":"exact"}

User: "Find cheapest dates to Rome under $600"
JSON: {"origin":"","originCity":"","destination":"ROM","destinationCity":"Rome","departureDate":"","returnDate":"","cabinClass":"","tripType":"oneway","maxPrice":600,"directOnly":false,"passengers":0,"carryOnBags":0,"checkedBags":0,"preferredAirlines":[],"maxStops":0,"flexibleDates":true,"dateMode":"flexible"}

User: "Round-trip from Atlanta to Dublin leaving 2027-05-10"
JSON: {"origin":"ATL","originCity":"Atlanta","destination":"DUB","destinationCity":"Dublin","departureDate":"2027-05-10","returnDate":"","cabinClass":"","tripType":"roundtrip","maxPrice":0,"directOnly":false,"passengers":0,"carryOnBags":0,"checkedBags":0,"preferredAirlines":[],"maxStops":0,"flexibleDates":false,"dateMode":"exact"}`,
		cal,
		nextWed.Format("2006-01-02"),
	)
}

var flightSearchIntentSchema = &JSONSchema{
	Type:        "object",
	Description: "Structured flight search parameters parsed from natural language query (designed for v2 scenario template reuse)",
	Properties: map[string]Property{
		"origin":            {Type: "string", Description: "3-letter IATA origin airport or metro code (e.g. JFK, SFO, LON), empty if unspecified"},
		"originCity":        {Type: "string", Description: "City name of departure (e.g. New York, London), empty if unspecified"},
		"destination":       {Type: "string", Description: "3-letter IATA destination airport or metro code (e.g. LHR, LAX, TYO), empty if unspecified"},
		"destinationCity":   {Type: "string", Description: "City name of arrival (e.g. London, Los Angeles), empty if unspecified"},
		"departureDate":     {Type: "string", Description: "Departure date in YYYY-MM-DD format, empty if unspecified or flexible"},
		"returnDate":        {Type: "string", Description: "Return date in YYYY-MM-DD format (empty if oneway or unspecified)"},
		"cabinClass":        {Type: "string", Description: "Cabin class if mentioned, else empty string", Enum: []string{"", "Economy", "Premium Economy", "Business", "First"}},
		"tripType":          {Type: "string", Description: "oneway or roundtrip", Enum: []string{"", "oneway", "roundtrip"}},
		"maxPrice":          {Type: "number", Description: "Maximum budget or price cap in USD (0 if none)"},
		"directOnly":        {Type: "boolean", Description: "True if nonstop / direct only"},
		"passengers":        {Type: "integer", Description: "Number of passengers (0 if unspecified)"},
		"carryOnBags":       {Type: "integer", Description: "Number of carry-on bags requested (0 if unspecified)"},
		"checkedBags":       {Type: "integer", Description: "Number of checked bags requested (0 if unspecified)"},
		"preferredAirlines": {Type: "array", Description: "Preferred airline names or 2-letter IATA codes (e.g. AA, DL, UA)", Items: &Property{Type: "string"}},
		"maxStops":          {Type: "integer", Description: "Maximum stops allowed (0 if unspecified)"},
		"flexibleDates":     {Type: "boolean", Description: "True if user asked for best/cheapest/flexible dates"},
		"dateMode":          {Type: "string", Description: "exact or flexible", Enum: []string{"exact", "flexible"}},
	},
	Required: []string{
		"origin",
		"destination",
		"departureDate",
		"cabinClass",
		"tripType",
	},
}

// ParseNaturalLanguagePrompt analyzes free-form user text and converts it into
// structured flight search parameters (FlightSearchIntent) using the LLM gateway
// with JSON schema enforcement.
// Repeated readings of identical search text on the same local calendar day are
// cached in Valkey for 60 seconds.
func ParseNaturalLanguagePrompt(ctx context.Context, prompt string) (*FlightSearchIntent, error) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return &FlightSearchIntent{
			RawPrompt:     prompt,
			MissingFields: []string{"origin", "destination", "departureDate"},
		}, nil
	}

	loc, tzName := userTimezoneFromContext(ctx)
	refTime := nowFunc().In(loc)
	localDate := refTime.Format("2006-01-02")

	kv := kvStoreFromContext(ctx)
	var cacheKey string
	if kv != nil {
		cacheKey = searchReadingCacheKey(trimmed, localDate, tzName)
		cached, err := kv.GetValue(cacheKey)
		if err != nil {
			return nil, fmt.Errorf("%w: search reading read failed: %v", ErrCacheUnavailable, err)
		}
		if cached != "" {
			var cachedIntent FlightSearchIntent
			if unmarshalErr := json.Unmarshal([]byte(cached), &cachedIntent); unmarshalErr == nil {
				return &cachedIntent, nil
			}
		}
	}

	intent, err := parsePromptWithGateway(ctx, trimmed, refTime, tzName)
	if err != nil {
		return nil, err
	}

	if kv != nil && cacheKey != "" {
		if raw, err := json.Marshal(intent); err == nil {
			if setErr := kv.SetValue(cacheKey, string(raw), searchReadingCacheTTL); setErr != nil {
				return nil, fmt.Errorf("%w: search reading write failed: %v", ErrCacheUnavailable, setErr)
			}
		}
	}

	return intent, nil
}

// parsePromptWithGateway runs the schema-enforced LLM parse with one bounded repair
// attempt if the provider returns malformed JSON. Returns ErrLLMUnavailable when the
// provider cannot be reached, or ErrLLMInvalidOutput when the output cannot be decoded.
func parsePromptWithGateway(ctx context.Context, prompt string, refTime time.Time, tzName string) (*FlightSearchIntent, error) {
	sessionID := chatSessionIDFromContext(ctx)
	gw := DefaultGateway()

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, flightParseBudget)
		defer cancel()
	}

	sysPrompt := buildFlightSearchSystemPrompt(refTime, tzName)
	req := GatewayRequest{
		ChatSessionID: sessionID,
		SystemPrompt:  sysPrompt,
		Prompt:        prompt,
		Schema:        flightSearchIntentSchema,
		Timeout:       flightParseAttemptTimeout,
	}

	resp, err := gw.Execute(ctx, req)
	if err != nil {
		if errors.Is(err, ErrSchemaValidation) {
			return nil, fmt.Errorf("%w: %v", ErrLLMInvalidOutput, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrLLMUnavailable, err)
	}
	if resp == nil || len(resp.RawJSON) == 0 {
		return nil, fmt.Errorf("%w: empty gateway response", ErrLLMInvalidOutput)
	}

	var intent FlightSearchIntent
	if unmarshalErr := json.Unmarshal(resp.RawJSON, &intent); unmarshalErr == nil {
		intent.RawPrompt = prompt
		normalizeFlightSearchIntent(&intent, prompt)
		return &intent, nil
	} else {
		// One bounded repair attempt before failing with ErrLLMInvalidOutput.
		repairReq := GatewayRequest{
			ChatSessionID: sessionID,
			SystemPrompt:  sysPrompt,
			Prompt: fmt.Sprintf(
				"Your previous JSON output could not be decoded (%v). Return ONLY valid JSON matching the schema for this query: %s",
				unmarshalErr,
				prompt,
			),
			Schema:  flightSearchIntentSchema,
			Timeout: flightParseAttemptTimeout,
		}
		repairResp, repairErr := gw.Execute(ctx, repairReq)
		if repairErr != nil {
			if errors.Is(repairErr, ErrSchemaValidation) {
				return nil, fmt.Errorf("%w: repair attempt failed: %v", ErrLLMInvalidOutput, repairErr)
			}
			return nil, fmt.Errorf("%w: repair attempt failed: %v", ErrLLMUnavailable, repairErr)
		}
		if repairResp == nil || len(repairResp.RawJSON) == 0 {
			return nil, fmt.Errorf("%w: empty repair response", ErrLLMInvalidOutput)
		}
		var repaired FlightSearchIntent
		if err2 := json.Unmarshal(repairResp.RawJSON, &repaired); err2 != nil {
			return nil, fmt.Errorf("%w: %v", ErrLLMInvalidOutput, err2)
		}
		repaired.RawPrompt = prompt
		normalizeFlightSearchIntent(&repaired, prompt)
		return &repaired, nil
	}
}

var (
	roundTripCueRE = regexp.MustCompile(`(?i)\b(round[\s-]?trip|return|returning|back on|for \d+\s+(day|days|night|nights|week|weeks)|weekend)\b|\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\s+\d{1,2}\s+(to|-|through)\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)|\d{4}-\d{2}-\d{2}\s+(to|-|through)\s+\d{4}-\d{2}-\d{2}`)
	airlineAliases = map[string]string{
		"ak":  "AS",
		"alp": "AS",
		"asa": "AS",
		"sia": "SQ",
		"dal": "DL",
		"ual": "UA",
		"aal": "AA",
		"swa": "WN",
		"jbu": "B6",
		"baw": "BA",
		"ibe": "IB",
	}
)

func normalizeFlightSearchIntent(intent *FlightSearchIntent, prompt string) {
	if intent == nil {
		return
	}
	intent.Origin = strings.ToUpper(strings.TrimSpace(intent.Origin))
	intent.OriginCity = strings.TrimSpace(intent.OriginCity)
	intent.Destination = strings.ToUpper(strings.TrimSpace(intent.Destination))
	intent.DestinationCity = strings.TrimSpace(intent.DestinationCity)
	intent.DepartureDate = strings.TrimSpace(intent.DepartureDate)
	intent.ReturnDate = strings.TrimSpace(intent.ReturnDate)

	lower := strings.ToLower(prompt)
	hasRoundTripCue := roundTripCueRE.MatchString(prompt)
	if strings.Contains(lower, "one-way") || strings.Contains(lower, "one way") || strings.Contains(lower, "oneway") {
		intent.TripType = "oneway"
		intent.ReturnDate = ""
	}
	if intent.CabinClass == "" {
		intent.CabinClass = "Economy"
	}

	// Defense-in-depth: clamp tripType to valid enum values.
	intent.TripType = strings.ToLower(strings.TrimSpace(intent.TripType))
	if intent.TripType != "oneway" && intent.TripType != "roundtrip" {
		if intent.ReturnDate != "" && hasRoundTripCue {
			intent.TripType = "roundtrip"
		} else {
			intent.TripType = "oneway"
		}
	}

	if intent.TripType == "oneway" {
		intent.ReturnDate = ""
	}
	if intent.Passengers <= 0 {
		intent.Passengers = 1
	}
	if intent.DateMode == "" {
		if intent.FlexibleDates {
			intent.DateMode = "flexible"
		} else {
			intent.DateMode = "exact"
		}
	}

	// Deterministically normalize preferred airline names/codes via traveldata + common aliases.
	if len(intent.PreferredAirlines) > 0 {
		normalized := make([]string, 0, len(intent.PreferredAirlines))
		seen := make(map[string]bool, len(intent.PreferredAirlines))
		for _, raw := range intent.PreferredAirlines {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			code := ""
			if alias, ok := airlineAliases[strings.ToLower(trimmed)]; ok {
				code = alias
			} else {
				code = traveldata.ResolveCarrierCode(trimmed, "")
			}
			code = strings.ToUpper(strings.TrimSpace(code))
			if code != "" && !seen[code] {
				normalized = append(normalized, code)
				seen[code] = true
			}
		}
		intent.PreferredAirlines = normalized
	}

	// Compute missingFields deterministically in Go instead of relying on LLM output.
	var missing []string
	if intent.Origin == "" && intent.OriginCity == "" {
		missing = append(missing, "origin")
	}
	if intent.Destination == "" && intent.DestinationCity == "" {
		missing = append(missing, "destination")
	}
	if intent.DepartureDate == "" {
		missing = append(missing, "departureDate")
	}
	if intent.TripType == "roundtrip" && intent.ReturnDate == "" {
		missing = append(missing, "returnDate")
	}
	intent.MissingFields = missing
}

// SearchAirlineAggregators queries external flight data sources (Skyscanner,
// Amadeus, Google Flights, or airline MCP servers).
//
// TODO(aggregator-integration):
//  1. Implement client adapter for flight aggregator APIs.
//  2. Alternatively, invoke MCP tool 'flights-search' in an agentic loop.
//  3. Normalize disparate provider responses into standard FlightResult slice.
//  4. Add Redis / in-memory cache to respect rate limits and reduce latency.
func SearchAirlineAggregators(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
	return generateRealisticMockFlights(intent), nil
}

// RankAndExplainWithLLM runs an LLM evaluation over candidate flight results to
// score them against the user's implicit preferences and output personalized reasoning.
//
// TODO(llm-ranking):
//  1. Format candidate flights into a concise prompt table (price, stops, carrier, schedule).
//  2. Ask LLM to evaluate trade-offs (e.g. "Is paying $50 more worth saving 3 hours layover?").
//  3. Pick top 3 recommendations and assign badges: "Cheapest", "Best Value", "Quickest".
//  4. Generate a 2-3 sentence conversational executive summary explaining why the
//     recommended flight was chosen.
//  5. Generate 2-3 intelligent follow-up suggestions (e.g. "Fly 1 day earlier to save $120").
func RankAndExplainWithLLM(ctx context.Context, intent *FlightSearchIntent, flights []FlightResult) (*LLMSearchResponse, error) {
	summary := fmt.Sprintf(
		"Analyzed flight options from %s to %s for %s. Found %d itineraries meeting your criteria.",
		intent.Origin, intent.Destination, intent.DepartureDate, len(flights),
	)

	reasoning := "No matching flights were returned for these dates and filters. Try flexible dates or nearby airports."
	if len(flights) > 0 {
		if flights[0].Price > 0 {
			hasKnownAirline := flights[0].Airline != "" && !strings.EqualFold(flights[0].Airline, "Airline")
			if flights[0].Stops == 0 {
				if hasKnownAirline {
					reasoning = fmt.Sprintf(
						"The top recommendation balances price and convenience with a nonstop option on %s starting at %.0f %s.",
						flights[0].Airline, flights[0].Price, flights[0].Currency,
					)
				} else {
					reasoning = fmt.Sprintf(
						"The top recommendation balances price and convenience with a nonstop option starting at %.0f %s.",
						flights[0].Price, flights[0].Currency,
					)
				}
			} else if flights[0].Stops > 0 {
				if hasKnownAirline {
					reasoning = fmt.Sprintf(
						"The top recommendation on %s starts at %.0f %s with %d stop(s).",
						flights[0].Airline, flights[0].Price, flights[0].Currency, flights[0].Stops,
					)
				} else {
					reasoning = fmt.Sprintf(
						"The top recommendation starts at %.0f %s with %d stop(s).",
						flights[0].Price, flights[0].Currency, flights[0].Stops,
					)
				}
			} else {
				if hasKnownAirline {
					reasoning = fmt.Sprintf(
						"The top recommendation on %s starts at %.0f %s.",
						flights[0].Airline, flights[0].Price, flights[0].Currency,
					)
				} else {
					reasoning = fmt.Sprintf(
						"The top recommendation starts at %.0f %s.",
						flights[0].Price, flights[0].Currency,
					)
				}
			}
		} else {
			reasoning = fmt.Sprintf(
				"Showing %d real operating airline route(s) for %s → %s (without synthetic prices). Connect FlightClaw for live bookable fares or click any route to check live prices on KAYAK.",
				len(flights), intent.Origin, intent.Destination,
			)
		}
	}

	followUps := []string{
		fmt.Sprintf("Would you like to explore flying out ±1 day from %s to see lower fares?", intent.DepartureDate),
		"Would you consider nearby alternate airports?",
		"Should I alert you if prices on this route drop below average?",
	}

	return &LLMSearchResponse{
		QueryIntent:        *intent,
		Results:            flights,
		Summary:            summary,
		Reasoning:          reasoning,
		SuggestedFollowUps: followUps,
	}, nil
}

// ExecuteLLMFlightSearch orchestrates the entire AI flight search lifecycle using the default mock aggregator.
func ExecuteLLMFlightSearch(ctx context.Context, req LLMSearchRequest) (*LLMSearchResponse, error) {
	return ExecuteLLMFlightSearchWithSearcher(ctx, req, nil)
}

// ExecuteLLMFlightSearchWithSearcher orchestrates prompt parsing -> live searcher (with mock fallback) -> ranking.
func ExecuteLLMFlightSearchWithSearcher(ctx context.Context, req LLMSearchRequest, searcher FlightSearcher) (*LLMSearchResponse, error) {
	if req.ChatSessionID != "" {
		ctx = WithChatSessionID(ctx, req.ChatSessionID)
	}
	if req.Timezone != "" {
		ctx = WithUserTimezone(ctx, req.Timezone)
	}
	var intent *FlightSearchIntent
	var err error

	hasStructuredCore := strings.TrimSpace(req.Origin) != "" &&
		strings.TrimSpace(req.Destination) != "" &&
		strings.TrimSpace(req.DepartureDate) != ""

	if strings.TrimSpace(req.Prompt) != "" {
		intent, err = ParseNaturalLanguagePrompt(ctx, req.Prompt)
		if err != nil {
			// If the caller already provided valid structured core fields, do not let an LLM
			// outage break a structured search; otherwise propagate the typed LLM/cache error.
			if errors.Is(err, ErrLLMUnavailable) && hasStructuredCore {
				intent = &FlightSearchIntent{
					RawPrompt: req.Prompt,
				}
			} else {
				return nil, fmt.Errorf("failed to parse flight prompt: %w", err)
			}
		}
	} else {
		intent = &FlightSearchIntent{
			Origin:        req.Origin,
			Destination:   req.Destination,
			DepartureDate: req.DepartureDate,
			ReturnDate:    req.ReturnDate,
			CabinClass:    req.CabinClass,
			MaxPrice:      req.MaxPrice,
			DirectOnly:    req.DirectOnly,
			Passengers:    req.Passengers,
			CarryOnBags:   req.CarryOnBags,
			CheckedBags:   req.CheckedBags,
			TripType:      "roundtrip",
		}
		if strings.TrimSpace(req.ReturnDate) == "" {
			intent.TripType = "oneway"
		}
	}

	if req.Origin != "" {
		code, aps := traveldata.ResolveSearchCode(req.Origin)
		intent.Origin = code
		intent.OriginAirports = airportCodes(aps)
	}
	if req.Destination != "" {
		code, aps := traveldata.ResolveSearchCode(req.Destination)
		intent.Destination = code
		intent.DestinationAirports = airportCodes(aps)
	}
	if req.DepartureDate != "" {
		intent.DepartureDate = req.DepartureDate
	}
	lowerPrompt := strings.ToLower(req.Prompt)
	promptMentionsRoundTrip := strings.Contains(lowerPrompt, "roundtrip") ||
		strings.Contains(lowerPrompt, "round-trip") ||
		strings.Contains(lowerPrompt, "round trip") ||
		strings.Contains(lowerPrompt, "return")
	if strings.EqualFold(strings.TrimSpace(req.TripType), "oneway") {
		intent.TripType = "oneway"
		intent.ReturnDate = ""
	} else if req.ReturnDate != "" {
		intent.ReturnDate = req.ReturnDate
		intent.TripType = "roundtrip"
	} else if req.DepartureDate != "" && !promptMentionsRoundTrip {
		// Respect structured form leaving return date empty unless prompt explicitly asks for round-trip.
		intent.TripType = "oneway"
		intent.ReturnDate = ""
	}
	if req.CabinClass != "" {
		intent.CabinClass = req.CabinClass
	}
	if req.MaxPrice > 0 {
		intent.MaxPrice = req.MaxPrice
	}
	if req.DirectOnly {
		intent.DirectOnly = true
	}
	if req.Passengers > 0 {
		intent.Passengers = req.Passengers
	}
	if req.CarryOnBags > 0 {
		intent.CarryOnBags = req.CarryOnBags
	}
	if req.CheckedBags > 0 {
		intent.CheckedBags = req.CheckedBags
	}
	if intent.Passengers <= 0 {
		intent.Passengers = 1
	}

	if intent.Origin == "" {
		intent.Origin = "NYC"
	}
	if len(intent.OriginAirports) == 0 {
		code, aps := traveldata.ResolveSearchCode(intent.Origin)
		intent.Origin = code
		intent.OriginAirports = airportCodes(aps)
	}
	if intent.Destination == "" {
		intent.Destination = "SFO"
	}
	if len(intent.DestinationAirports) == 0 {
		code, aps := traveldata.ResolveSearchCode(intent.Destination)
		intent.Destination = code
		intent.DestinationAirports = airportCodes(aps)
	}
	if intent.DepartureDate == "" {
		intent.DepartureDate = time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	}
	if intent.CabinClass == "" {
		intent.CabinClass = "Economy"
	}

	kayakURL := BuildKayakSearchURLWithOptions(KayakSearchOptions{
		Origin:        intent.Origin,
		Destination:   intent.Destination,
		DepartureDate: intent.DepartureDate,
		ReturnDate:    intent.ReturnDate,
		CabinClass:    intent.CabinClass,
		Passengers:    intent.Passengers,
		NonstopOnly:   intent.DirectOnly,
		CarryOnBags:   intent.CarryOnBags,
		CheckedBags:   intent.CheckedBags,
	})

	source := "not_connected"
	sourceNote := "Connect FlightClaw to search live airline schedules and fares across 300+ airlines."
	var candidates []FlightResult

	if searcher != nil {
		liveCandidates, searchErr := searcher.Search(ctx, intent)
		if searchErr == nil && len(liveCandidates) > 0 {
			candidates = liveCandidates
			source = "flightclaw"
			sourceNote = ""
		} else if searchErr != nil {
			if errors.Is(searchErr, ErrSearcherUnauthorized) {
				source = "flightclaw_auth_expired"
				sourceNote = "Your FlightClaw session expired or was revoked. Reconnect FlightClaw to search live fares, or view fares on KAYAK."
			} else {
				source = "flightclaw_error"
				sourceNote = "FlightClaw live search failed (" + searchErr.Error() + "). You can retry or view live fares directly on KAYAK."
			}
		} else {
			source = "flightclaw"
			sourceNote = "FlightClaw returned no live offers for this route and date. Try different dates or check KAYAK."
		}
	}

	if len(candidates) == 0 {
		routeOpts := traveldata.LookupRouteOptions(intent.OriginAirports, intent.DestinationAirports)
		if intent.DirectOnly {
			filtered := routeOpts[:0]
			for _, opt := range routeOpts {
				if opt.Stops == 0 {
					filtered = append(filtered, opt)
				}
			}
			routeOpts = filtered
		}
		if len(routeOpts) > 0 {
			candidates = routeOptionsToFlightResults(routeOpts, intent)
			if source == "not_connected" {
				source = "route_directory"
				sourceNote = "Showing real operating airline routes (no live prices yet). Connect FlightClaw for live fares or click any route to check prices on KAYAK."
			}
		}
	}

	resp, err := RankAndExplainWithLLM(ctx, intent, candidates)
	if err != nil {
		return nil, err
	}
	resp.Source = source
	resp.SourceNote = sourceNote
	resp.PartnerURL = kayakURL
	if source == "route_directory" {
		resp.Summary = fmt.Sprintf("Found %d valid operating route(s) for %s → %s on %s.", len(candidates), intent.Origin, intent.Destination, intent.DepartureDate)
	} else if source == "not_connected" {
		resp.Summary = fmt.Sprintf("Ready to search %s → %s on %s. Connect FlightClaw to load live fares.", intent.Origin, intent.Destination, intent.DepartureDate)
		resp.Reasoning = "Live flight results require a connected FlightClaw account so we only show real, bookable flights rather than synthetic estimates."
	}
	return resp, nil
}

func routeOptionsToFlightResults(opts []traveldata.RouteOption, intent *FlightSearchIntent) []FlightResult {
	out := make([]FlightResult, 0, len(opts))
	for _, opt := range opts {
		origCity := opt.Origin
		if ap, ok := traveldata.GetAirport(opt.Origin); ok && ap.City != "" {
			origCity = ap.City
		}
		destCity := opt.Destination
		if ap, ok := traveldata.GetAirport(opt.Destination); ok && ap.City != "" {
			destCity = ap.City
		}
		kayakURL := BuildKayakSearchURLWithOptions(KayakSearchOptions{
			Origin:        opt.Origin,
			Destination:   opt.Destination,
			DepartureDate: intent.DepartureDate,
			ReturnDate:    intent.ReturnDate,
			CabinClass:    intent.CabinClass,
			Passengers:    intent.Passengers,
			AirlineCode:   opt.AirlineCode,
			NonstopOnly:   opt.Stops == 0,
			CarryOnBags:   intent.CarryOnBags,
			CheckedBags:   intent.CheckedBags,
		})

		tags := []string{"Route Directory"}
		if opt.Stops == 0 {
			tags = append(tags, "Nonstop")
		} else {
			tags = append(tags, fmt.Sprintf("%d Stop", opt.Stops))
		}

		reason := fmt.Sprintf("%s operates nonstop service between %s and %s (%s). Check live fares on KAYAK or connect FlightClaw.", opt.AirlineName, opt.Origin, opt.Destination, opt.Duration)
		if opt.Stops > 0 && len(opt.StopAirports) > 0 {
			reason = fmt.Sprintf("%s serves %s → %s with 1 stop via %s. Check live fares on KAYAK or connect FlightClaw.", opt.AirlineName, opt.Origin, opt.Destination, opt.StopAirports[0])
		}

		out = append(out, FlightResult{
			ID:                      fmt.Sprintf("route-%s-%s-%s", strings.ToLower(opt.AirlineCode), opt.Origin, opt.Destination),
			Airline:                 opt.AirlineName,
			AirlineCode:             opt.AirlineCode,
			FlightNumber:            opt.Frequency,
			Origin:                  opt.Origin,
			OriginCity:              origCity,
			Destination:             opt.Destination,
			DestinationCity:         destCity,
			DepartureTime:           "",
			ArrivalTime:             "",
			Duration:                opt.Duration,
			Stops:                   opt.Stops,
			StopAirports:            opt.StopAirports,
			Price:                   0,
			Currency:                "",
			CabinClass:              intent.CabinClass,
			BookingLink:             kayakURL,
			PartnerURL:              kayakURL,
			LLMRecommendationReason: reason,
			Tags:                    tags,
		})
	}
	return out
}

// KayakSearchOptions configures path segments and fs= filter parameters for KAYAK flight URLs.
type KayakSearchOptions struct {
	Origin        string
	Destination   string
	DepartureDate string
	ReturnDate    string
	CabinClass    string
	Passengers    int
	AirlineCode   string // Single IATA airline code (e.g. "AA") -> fs=airlines=~AA
	NonstopOnly   bool   // Adds stops=0 to fs= filter string
	CarryOnBags   int    // Adds cfc=<n> to fs= filter string
	CheckedBags   int    // Adds bfc=<n> to fs= filter string
	Sort          string // Defaults to "bestflight_a"
}

// BuildKayakSearchURLWithOptions builds a KAYAK flight search deep link with optional airline & stops filters.
// Example: https://www.kayak.com/flights/LGA-ORD/2026-12-19?sort=bestflight_a&fs=airlines%3D~AA%3Bstops%3D0
func BuildKayakSearchURLWithOptions(opts KayakSearchOptions) string {
	orig := strings.ToUpper(strings.TrimSpace(opts.Origin))
	dst := strings.ToUpper(strings.TrimSpace(opts.Destination))
	path := fmt.Sprintf("https://www.kayak.com/flights/%s-%s/%s", orig, dst, strings.TrimSpace(opts.DepartureDate))
	if ret := strings.TrimSpace(opts.ReturnDate); ret != "" {
		path += "/" + ret
	}
	switch strings.ToLower(strings.TrimSpace(opts.CabinClass)) {
	case "premium economy", "premium_economy", "premium":
		path += "/premium"
	case "business":
		path += "/business"
	case "first", "first class":
		path += "/first"
	}
	if opts.Passengers > 1 {
		path += fmt.Sprintf("/%dadults", opts.Passengers)
	}

	sortVal := strings.TrimSpace(opts.Sort)
	if sortVal == "" {
		sortVal = "bestflight_a"
	}

	var filters []string
	if airline := strings.ToUpper(strings.TrimSpace(opts.AirlineCode)); airline != "" {
		filters = append(filters, "airlines=~"+airline)
	}
	if opts.NonstopOnly {
		filters = append(filters, "stops=0")
	}
	if opts.CheckedBags > 0 {
		filters = append(filters, fmt.Sprintf("bfc=%d", opts.CheckedBags))
	}
	if opts.CarryOnBags > 0 {
		filters = append(filters, fmt.Sprintf("cfc=%d", opts.CarryOnBags))
	}

	rawQuery := "sort=" + url.QueryEscape(sortVal)
	if len(filters) > 0 {
		rawQuery += "&fs=" + url.QueryEscape(strings.Join(filters, ";"))
	}
	return path + "?" + rawQuery
}

// BuildKayakSearchURL builds a clean KAYAK flight search deep link for the given route and dates.
func BuildKayakSearchURL(origin, dest, depDate, retDate, cabin string, passengers int) string {
	return BuildKayakSearchURLWithOptions(KayakSearchOptions{
		Origin:        origin,
		Destination:   dest,
		DepartureDate: depDate,
		ReturnDate:    retDate,
		CabinClass:    cabin,
		Passengers:    passengers,
	})
}

// Helper: build direct partner search URL for user convenience
func buildPartnerSearchURL(origin, dest, depDate, retDate, cabin string) string {
	return BuildKayakSearchURL(origin, dest, depDate, retDate, cabin, 1)
}

func airportCodes(aps []traveldata.Airport) []string {
	if len(aps) == 0 {
		return nil
	}
	codes := make([]string, 0, len(aps))
	for _, ap := range aps {
		if ap.Code != "" {
			codes = append(codes, ap.Code)
		}
	}
	return codes
}

// generateRealisticMockFlights produces realistic candidate flights
// matching the specified intent so the UI is fully functional right away.
func generateRealisticMockFlights(intent *FlightSearchIntent) []FlightResult {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))

	type carrierPreset struct {
		Name      string
		Code      string
		BasePrice float64
	}

	carriers := []carrierPreset{
		{"Delta Air Lines", "DL", 420.0},
		{"United Airlines", "UA", 410.0},
		{"American Airlines", "AA", 395.0},
		{"JetBlue Airways", "B6", 365.0},
		{"British Airways", "BA", 580.0},
		{"Lufthansa", "LH", 610.0},
	}

	originCity := intent.Origin
	if ap, ok := traveldata.GetAirport(intent.Origin); ok && ap.City != "" {
		originCity = ap.City
	}
	destCity := intent.Destination
	if ap, ok := traveldata.GetAirport(intent.Destination); ok && ap.City != "" {
		destCity = ap.City
	}

	results := make([]FlightResult, 0, 5)

	cabinMultiplier := 1.0
	switch strings.ToLower(intent.CabinClass) {
	case "premium economy":
		cabinMultiplier = 1.6
	case "business":
		cabinMultiplier = 3.2
	case "first":
		cabinMultiplier = 5.0
	}

	partnerLink := buildPartnerSearchURL(intent.Origin, intent.Destination, intent.DepartureDate, intent.ReturnDate, intent.CabinClass)

	// 1. Direct "Best" option
	dlPrice := float64(int(carriers[0].BasePrice*cabinMultiplier + float64(r.Intn(40)-20)))
	results = append(results, FlightResult{
		ID:                      "fl-best-1",
		Airline:                 carriers[0].Name,
		AirlineCode:             carriers[0].Code,
		FlightNumber:            fmt.Sprintf("%s %d", carriers[0].Code, 100+r.Intn(800)),
		Origin:                  intent.Origin,
		OriginCity:              originCity,
		Destination:             intent.Destination,
		DestinationCity:         destCity,
		DepartureTime:           "08:15",
		ArrivalTime:             "11:40",
		Duration:                "5h 25m",
		Stops:                   0,
		Price:                   dlPrice,
		Currency:                "USD",
		CabinClass:              intent.CabinClass,
		BookingLink:             partnerLink,
		PartnerURL:              partnerLink,
		LLMRecommendationReason: "Best overall balance: Nonstop, highly rated on-time arrival, free Wi-Fi and seat selection included.",
		Tags:                    []string{"Best", "AI Pick"},
	})

	// 2. Direct "Cheapest" option
	jbPrice := float64(int(carriers[3].BasePrice*cabinMultiplier - float64(r.Intn(30)+10)))
	results = append(results, FlightResult{
		ID:                      "fl-cheapest-2",
		Airline:                 carriers[3].Name,
		AirlineCode:             carriers[3].Code,
		FlightNumber:            fmt.Sprintf("%s %d", carriers[3].Code, 400+r.Intn(400)),
		Origin:                  intent.Origin,
		OriginCity:              originCity,
		Destination:             intent.Destination,
		DestinationCity:         destCity,
		DepartureTime:           "06:30",
		ArrivalTime:             "09:50",
		Duration:                "5h 20m",
		Stops:                   0,
		Price:                   jbPrice,
		Currency:                "USD",
		CabinClass:              intent.CabinClass,
		BookingLink:             partnerLink,
		PartnerURL:              partnerLink,
		LLMRecommendationReason: "Lowest fare available: Early morning departure with generous seat pitch and carry-on included.",
		Tags:                    []string{"Cheapest"},
	})

	// 3. Quickest / Afternoon direct
	uaPrice := float64(int(carriers[1].BasePrice*cabinMultiplier + float64(r.Intn(35))))
	results = append(results, FlightResult{
		ID:                      "fl-quickest-3",
		Airline:                 carriers[1].Name,
		AirlineCode:             carriers[1].Code,
		FlightNumber:            fmt.Sprintf("%s %d", carriers[1].Code, 200+r.Intn(500)),
		Origin:                  intent.Origin,
		OriginCity:              originCity,
		Destination:             intent.Destination,
		DestinationCity:         destCity,
		DepartureTime:           "14:00",
		ArrivalTime:             "17:10",
		Duration:                "5h 10m",
		Stops:                   0,
		Price:                   uaPrice,
		Currency:                "USD",
		CabinClass:              intent.CabinClass,
		BookingLink:             partnerLink,
		PartnerURL:              partnerLink,
		LLMRecommendationReason: "Fastest non-stop flight duration with convenient afternoon departure time.",
		Tags:                    []string{"Quickest"},
	})

	// 4. Connecting option (if DirectOnly is not strictly required)
	if !intent.DirectOnly {
		aaPrice := float64(int((carriers[2].BasePrice*cabinMultiplier)*0.85 + float64(r.Intn(20))))
		results = append(results, FlightResult{
			ID:                      "fl-layover-4",
			Airline:                 carriers[2].Name,
			AirlineCode:             carriers[2].Code,
			FlightNumber:            fmt.Sprintf("%s %d", carriers[2].Code, 800+r.Intn(200)),
			Origin:                  intent.Origin,
			OriginCity:              originCity,
			Destination:             intent.Destination,
			DestinationCity:         destCity,
			DepartureTime:           "10:45",
			ArrivalTime:             "17:55",
			Duration:                "8h 10m",
			Stops:                   1,
			StopAirports:            []string{"DFW"},
			Price:                   aaPrice,
			Currency:                "USD",
			CabinClass:              intent.CabinClass,
			BookingLink:             partnerLink,
			PartnerURL:              partnerLink,
			LLMRecommendationReason: "Budget 1-stop option: 1h 25m layover at Dallas/Fort Worth, saving $75 compared to direct.",
			Tags:                    []string{"Budget Option"},
		})
	}

	return results
}

package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"travel-app/internal/traveldata"
)

const (
	scenarioReadingCachePrefix = "scenario_reading:"
	scenarioReadingCacheTTL    = 60 * time.Second
	scenarioParseAttemptBudget = 45 * time.Second
	scenarioParseTotalBudget   = 95 * time.Second
	scenarioParseMaxTokens     = 1536

	// DefaultMaxScenarios caps candidate trips expanded from a single prompt.
	DefaultMaxScenarios = 8
	// HardMaxScenarios is the upper ceiling callers can request via MaxScenarios.
	HardMaxScenarios = 12
)

// ScenarioSearchRequest is the input payload for POST /api/llm/scenarios/search.
type ScenarioSearchRequest struct {
	ChatSessionID       string `json:"chatSessionId,omitempty"`
	Prompt              string `json:"prompt"`
	Timezone            string `json:"timezone,omitempty"`
	MaxScenarios        int    `json:"maxScenarios,omitempty"`
	ReturnCarrierPolicy string `json:"returnCarrierPolicy,omitempty"` // "" | "match_outbound" | "any"
	ExpandOnly          bool   `json:"expandOnly,omitempty"`
	// IncludeLegPlans turns addresses and named stays into concrete door-to-door legs
	// (geocoded endpoints, ground transfers, lodging spans). It is opt-in because it
	// may call external address/rate providers.
	IncludeLegPlans bool `json:"includeLegPlans,omitempty"`
}

// ScenarioSearchResponse is the structured output of POST /api/llm/scenarios/search.
type ScenarioSearchResponse struct {
	Status     string              `json:"status"` // "expanded" | "completed" | "partial" | "failed"
	LegResults []ScenarioLegResult `json:"legResults,omitempty"`
	ExpandedScenarioSet
}

// ScenarioTemplate captures creative multi-date, door-to-door trip constraints
// extracted by the LLM before deterministic Go validation and calendar expansion.
type ScenarioTemplate struct {
	Origin      ScenarioPlaceSpec   `json:"origin"`
	Destination ScenarioPlaceSpec   `json:"destination"`
	Lodging     ScenarioLodgingSpec `json:"lodging"`
	Schedule    ScenarioDateSpec    `json:"schedule"`
	AnchorEvent *AnchorEventSpec    `json:"anchorEvent,omitempty"`
	Outbound    ScenarioLegRule     `json:"outbound"`
	Return      ScenarioLegRule     `json:"return"`
	Traveler    ScenarioTraveler    `json:"traveler"`
	Ambiguities []ScenarioAmbiguity `json:"ambiguities,omitempty"`
	RawPrompt   string              `json:"rawPrompt,omitempty"`
}

// ScenarioPlaceSpec represents a user-specified place, address, neighborhood, or city.
type ScenarioPlaceSpec struct {
	Query     string `json:"query"`
	CityHint  string `json:"cityHint,omitempty"`
	MetroHint string `json:"metroHint,omitempty"`
	Country   string `json:"country,omitempty"`
}

// ScenarioLodgingSpec captures an implied or named place to stay.
type ScenarioLodgingSpec struct {
	Mentioned     bool   `json:"mentioned"`
	NameOrAddress string `json:"nameOrAddress,omitempty"`
	KindHint      string `json:"kindHint,omitempty"` // "hotel" | "apartment" | "home" | "unknown"
}

// ScenarioDateSpec supports explicit pairs, loop-style relative offsets (e.g. i-1),
// and recurring ranges so Go can resolve calendar math and enforce scenario limits.
type ScenarioDateSpec struct {
	Mode              string             `json:"mode"` // "anchor_loop" | "explicit_pairs" | "recurring" | "missing"
	AnchorYear        int                `json:"anchorYear,omitempty"`
	AnchorMonth       int                `json:"anchorMonth,omitempty"`
	AnchorDays        []int              `json:"anchorDays,omitempty"`
	AnchorDates       []string           `json:"anchorDates,omitempty"`
	OutboundDayOffset int                `json:"outboundDayOffset,omitempty"`
	ReturnDayOffset   int                `json:"returnDayOffset,omitempty"`
	ExplicitPairs     []ScenarioDatePair `json:"explicitPairs,omitempty"`
	RangeStart        string             `json:"rangeStart,omitempty"`
	RangeEnd          string             `json:"rangeEnd,omitempty"`
	Frequency         string             `json:"frequency,omitempty"` // "daily" | "weekly" | "weekdays" | "weekends"
	DaysOfWeek        []string           `json:"daysOfWeek,omitempty"`
	TripLengthDays    int                `json:"tripLengthDays,omitempty"`
}

// ScenarioDatePair represents one explicit outbound/return/anchor date tuple.
type ScenarioDatePair struct {
	OutboundDate string `json:"outboundDate"`
	ReturnDate   string `json:"returnDate,omitempty"`
	AnchorDate   string `json:"anchorDate,omitempty"`
}

// AnchorEventSpec captures the destination anchor event (e.g., meeting window).
type AnchorEventSpec struct {
	Title          string            `json:"title,omitempty"`
	Location       ScenarioPlaceSpec `json:"location"`
	StartTimeLocal string            `json:"startTimeLocal,omitempty"` // 24h HH:MM
	EndTimeLocal   string            `json:"endTimeLocal,omitempty"`   // 24h HH:MM
	TimezoneHint   string            `json:"timezoneHint,omitempty"`
}

// ScenarioLegRule captures directional flight time and airline constraints.
type ScenarioLegRule struct {
	TimeWindow        string   `json:"timeWindow,omitempty"` // "morning"|"afternoon"|"evening"|"late_evening"|"after_anchor"|"any"
	EarliestDepLocal  string   `json:"earliestDepLocal,omitempty"`
	LatestArrLocal    string   `json:"latestArrLocal,omitempty"`
	PreferredAirlines []string `json:"preferredAirlines,omitempty"`
	CarrierRequired   bool     `json:"carrierRequired"`
	CarrierMentioned  bool     `json:"carrierMentioned"`
	DirectOnly        bool     `json:"directOnly"`
	MaxStops          int      `json:"maxStops,omitempty"`
}

// ScenarioTraveler captures passenger, cabin, bag, and budget constraints.
type ScenarioTraveler struct {
	Passengers  int     `json:"passengers,omitempty"`
	CabinClass  string  `json:"cabinClass,omitempty"`
	CarryOnBags int     `json:"carryOnBags,omitempty"`
	CheckedBags int     `json:"checkedBags,omitempty"`
	MaxPriceUSD float64 `json:"maxPriceUsd,omitempty"`
}

// ScenarioAmbiguity captures an underspecified constraint and default assumption.
type ScenarioAmbiguity struct {
	Field             string `json:"field"`
	Question          string `json:"question,omitempty"`
	DefaultAssumption string `json:"defaultAssumption"`
}

// ExpandedScenarioSet is the deterministic Go expansion of a ScenarioTemplate.
type ExpandedScenarioSet struct {
	Template         ScenarioTemplate     `json:"template"`
	Origin           ResolvedScenarioHub  `json:"origin"`
	Destination      ResolvedScenarioHub  `json:"destination"`
	Scenarios        []ScenarioCandidate  `json:"scenarios"`
	UniqueFlightLegs []FlightSearchIntent `json:"uniqueFlightLegs"`
	Assumptions      []ScenarioAssumption `json:"assumptions"`
	// LegPlanning reports the outcome of opt-in door-to-door leg planning.
	LegPlanning *ScenarioLegPlanning `json:"legPlanning,omitempty"`
}

// ScenarioLegPlanning summarises door-to-door leg planning for the expanded set.
type ScenarioLegPlanning struct {
	Status  string   `json:"status"` // "ok" | "partial" | "failed"
	Planned int      `json:"planned"`
	Failed  int      `json:"failed"`
	Notes   []string `json:"notes,omitempty"`
}

// ResolvedScenarioHub describes a validated metro/airport group and its timezone.
type ResolvedScenarioHub struct {
	Query        string   `json:"query"`
	Code         string   `json:"code"`
	City         string   `json:"city"`
	Airports     []string `json:"airports"`
	IANATimezone string   `json:"ianaTimezone"`
}

// ScenarioCandidate represents a single concrete candidate trip generated from the template.
type ScenarioCandidate struct {
	ID              string             `json:"id"`
	Label           string             `json:"label"`
	AnchorDate      string             `json:"anchorDate"`
	OutboundIntent  FlightSearchIntent `json:"outboundIntent"`
	ReturnIntent    FlightSearchIntent `json:"returnIntent"`
	LodgingNights   int                `json:"lodgingNights"`
	OutboundWindow  string             `json:"outboundWindow,omitempty"`
	ReturnWindow    string             `json:"returnWindow,omitempty"`
	AnchorStartISO  string             `json:"anchorStartIso,omitempty"`
	AnchorEndISO    string             `json:"anchorEndIso,omitempty"`
	// LegPlan is populated only when leg planning was requested; it holds the
	// concrete door-to-door chain plus priced-or-unpriced lodging spans.
	LegPlan         *LegPlan           `json:"legPlan,omitempty"`
	Status          string             `json:"status,omitempty"` // "complete" | "partial" | "failed"
	OutboundFlights []FlightResult     `json:"outboundFlights,omitempty"`
	ReturnFlights   []FlightResult     `json:"returnFlights,omitempty"`
	OutboundError   string             `json:"outboundError,omitempty"`
	ReturnError     string             `json:"returnError,omitempty"`
}

// ScenarioLegResult represents the execution outcome of a single unique flight leg.
type ScenarioLegResult struct {
	LegKey    string             `json:"legKey"`
	Intent    FlightSearchIntent `json:"intent"`
	Flights   []FlightResult     `json:"flights,omitempty"`
	Status    string             `json:"status"`              // "ok" | "failed"
	ErrorCode string             `json:"errorCode,omitempty"` // "timeout" | "budget_exhausted" | "no_fares" | "upstream_error"
	Error     string             `json:"error,omitempty"`
	Cached    bool               `json:"cached,omitempty"`
}

// ScenarioAssumption documents an explicit assumption made during expansion.
type ScenarioAssumption struct {
	Field       string `json:"field"`
	Assumption  string `json:"assumption"`
	Alternative string `json:"alternative,omitempty"`
}

var placeSpecSchema = Property{
	Type: "object",
	Properties: map[string]Property{
		"query":     {Type: "string", Description: "Street address, neighborhood, landmark, or city from the prompt"},
		"cityHint":  {Type: "string", Description: "City name if known, else empty"},
		"metroHint": {Type: "string", Description: "3-letter IATA airport or metro code if obvious, else empty"},
		"country":   {Type: "string", Description: "Country name or ISO code if clear, else empty"},
	},
	Required: []string{"query", "cityHint", "metroHint"},
}

var legRuleSchema = Property{
	Type: "object",
	Properties: map[string]Property{
		"timeWindow":        {Type: "string", Enum: []string{"", "morning", "afternoon", "evening", "late_evening", "after_anchor", "any"}},
		"earliestDepLocal":  {Type: "string", Description: "24h HH:MM earliest local departure, or empty"},
		"latestArrLocal":    {Type: "string", Description: "24h HH:MM latest local arrival, or empty"},
		"preferredAirlines": {Type: "array", Items: &Property{Type: "string"}},
		"carrierRequired":   {Type: "boolean"},
		"carrierMentioned":  {Type: "boolean"},
		"directOnly":        {Type: "boolean"},
		"maxStops":          {Type: "integer"},
	},
	Required: []string{"timeWindow", "preferredAirlines", "carrierRequired", "carrierMentioned", "directOnly"},
}

var scenarioTemplateSchema = &JSONSchema{
	Type:        "object",
	Description: "Structured multi-date door-to-door travel scenario template",
	Properties: map[string]Property{
		"origin":      placeSpecSchema,
		"destination": placeSpecSchema,
		"lodging": {
			Type: "object",
			Properties: map[string]Property{
				"mentioned":     {Type: "boolean"},
				"nameOrAddress": {Type: "string"},
				"kindHint":      {Type: "string", Enum: []string{"", "hotel", "apartment", "home", "unknown"}},
			},
			Required: []string{"mentioned", "nameOrAddress", "kindHint"},
		},
		"schedule": {
			Type: "object",
			Properties: map[string]Property{
				"mode":              {Type: "string", Enum: []string{"anchor_loop", "explicit_pairs", "recurring", "missing"}},
				"anchorYear":        {Type: "integer"},
				"anchorMonth":       {Type: "integer"},
				"anchorDays":        {Type: "array", Items: &Property{Type: "integer"}},
				"anchorDates":       {Type: "array", Items: &Property{Type: "string"}},
				"outboundDayOffset": {Type: "integer"},
				"returnDayOffset":   {Type: "integer"},
				"explicitPairs": {
					Type: "array",
					Items: &Property{
						Type: "object",
						Properties: map[string]Property{
							"outboundDate": {Type: "string"},
							"returnDate":   {Type: "string"},
							"anchorDate":   {Type: "string"},
						},
						Required: []string{"outboundDate"},
					},
				},
				"rangeStart":     {Type: "string"},
				"rangeEnd":       {Type: "string"},
				"frequency":      {Type: "string", Enum: []string{"", "daily", "weekly", "weekdays", "weekends"}},
				"daysOfWeek":     {Type: "array", Items: &Property{Type: "string"}},
				"tripLengthDays": {Type: "integer"},
			},
			Required: []string{
				"mode",
				"anchorYear",
				"anchorMonth",
				"anchorDays",
				"outboundDayOffset",
				"returnDayOffset",
				"rangeStart",
				"rangeEnd",
				"frequency",
			},
		},
		"anchorEvent": {
			Type: "object",
			Properties: map[string]Property{
				"title":          {Type: "string"},
				"location":       placeSpecSchema,
				"startTimeLocal": {Type: "string"},
				"endTimeLocal":   {Type: "string"},
				"timezoneHint":   {Type: "string"},
			},
			Required: []string{"location", "startTimeLocal", "endTimeLocal"},
		},
		"outbound": legRuleSchema,
		"return":   legRuleSchema,
		"traveler": {
			Type: "object",
			Properties: map[string]Property{
				"passengers":  {Type: "integer"},
				"cabinClass":  {Type: "string", Enum: []string{"", "Economy", "Premium Economy", "Business", "First"}},
				"carryOnBags": {Type: "integer"},
				"checkedBags": {Type: "integer"},
				"maxPriceUsd": {Type: "number"},
			},
			Required: []string{"passengers", "cabinClass"},
		},
		"ambiguities": {
			Type: "array",
			Items: &Property{
				Type: "object",
				Properties: map[string]Property{
					"field":             {Type: "string"},
					"question":          {Type: "string"},
					"defaultAssumption": {Type: "string"},
				},
				Required: []string{"field", "defaultAssumption"},
			},
		},
	},
	Required: []string{"origin", "destination", "lodging", "schedule", "outbound", "return", "traveler"},
}

func scenarioReadingCacheKey(prompt, localDate, tzName string) string {
	clean := strings.ToLower(strings.TrimSpace(prompt))
	keyInput := strings.Join([]string{localDate, tzName, clean}, "|")
	sum := sha256.Sum256([]byte(keyInput))
	return scenarioReadingCachePrefix + hex.EncodeToString(sum[:12])
}

func buildScenarioSystemPrompt(refTime time.Time, tzName string) string {
	cal := buildFlightSearchCalendar(refTime, tzName)
	return fmt.Sprintf(`You parse creative, multi-date, door-to-door travel prompts into a structured JSON scenario template.
%s

Rules:
- Return ONLY valid JSON matching the schema. Use "" for unused/unknown strings, 0 for unused/unknown numbers, false for unknown booleans, [] for unused/unknown arrays. Do NOT invent missing origin, destination, or dates.
- Handle typos, shorthand, pseudo-code loops, street addresses, neighborhoods, and named venues faithfully.
- Places: put the raw address/neighborhood/landmark in "query", the city name in "cityHint", and leave "metroHint" as "" unless the prompt explicitly states a 3-letter IATA airport/metro code.
- Lodging: if a stay place is named, set lodging.mentioned=true, put its name/address in nameOrAddress, and set kindHint="unknown" unless the prompt explicitly says hotel, apartment, or home.
- Schedule modes:
  1. "anchor_loop": for indexed/looped or relative-offset dates. Always populate anchorYear, anchorMonth (1-12), anchorDays (integers) or anchorDates (YYYY-MM-DD), outboundDayOffset (integer, e.g. -1), and returnDayOffset (integer, e.g. 0), and leave explicitPairs=[] and rangeStart=""/rangeEnd="". NEVER write arithmetic strings like "2027-01-01-1" in explicitPairs.
  2. "explicit_pairs": for concrete date pairs listed directly in explicitPairs.
  3. "recurring": for recurring date ranges. Always populate rangeStart (YYYY-MM-DD), rangeEnd (YYYY-MM-DD), frequency ("daily"|"weekly"|"weekdays"|"weekends"), daysOfWeek, and tripLengthDays.
  4. "missing": when no travel dates are provided.
- Anchor event: if a meeting/event window is mentioned, populate location, 24h startTimeLocal/endTimeLocal ("HH:MM"), and timezoneHint.
- Carrier rules: capture outbound and return airline preferences separately. Set carrierMentioned=false on a leg if no airline was specified for that leg.
- Lodging is opt-in: set lodging.mentioned=true only when the user names a specific place to stay. Never invent a hotel, and never assume a nightly rate. When no stay is named, leave mentioned=false with empty nameOrAddress/kindHint — the solver then reports "no lodging cost assumed".
- Places: copy addresses verbatim into place.query (street number, street, unit/floor). Put the city in cityHint rather than rewriting the street line. Do not try to turn an address into an airport code; deterministic geocoding resolves that.
- Ambiguities: list underspecified constraints (e.g. return airline unspecified when outbound has one) with defaultAssumption. Do not add an ambiguity asking whether an address is a hotel: place type is resolved from map data, not from the traveler.

Examples:
User: "Compare trips from South Congress, Austin to Downtown Seattle staying at The Cedar. for i in [10, 11]: fly out Feb i-1 2027 night on Delta, workshop 9am-11am PST Feb i, return after"
JSON: {"origin":{"query":"South Congress, Austin","cityHint":"Austin","metroHint":""},"destination":{"query":"Downtown Seattle","cityHint":"Seattle","metroHint":""},"lodging":{"mentioned":true,"nameOrAddress":"The Cedar","kindHint":"unknown"},"schedule":{"mode":"anchor_loop","anchorYear":2027,"anchorMonth":2,"anchorDays":[10,11],"outboundDayOffset":-1,"returnDayOffset":0,"rangeStart":"","rangeEnd":"","frequency":""},"anchorEvent":{"title":"workshop","location":{"query":"Downtown Seattle","cityHint":"Seattle","metroHint":""},"startTimeLocal":"09:00","endTimeLocal":"11:00","timezoneHint":"PST"},"outbound":{"timeWindow":"late_evening","preferredAirlines":["DL"],"carrierRequired":true,"carrierMentioned":true,"directOnly":false},"return":{"timeWindow":"after_anchor","earliestDepLocal":"","preferredAirlines":[],"carrierRequired":false,"carrierMentioned":false,"directOnly":false},"traveler":{"passengers":1,"cabinClass":"Economy"},"ambiguities":[{"field":"return.preferredAirlines","question":"Should the return flight also be on Delta?","defaultAssumption":"Search all airlines on return while keeping Delta on outbound."},{"field":"lodging","question":"Is The Cedar a hotel or private stay?","defaultAssumption":"Assume no hotel cost until lodging type is confirmed."}]}

User: "Check flights from Boston to Miami for every day in 2028"
JSON: {"origin":{"query":"Boston","cityHint":"Boston","metroHint":""},"destination":{"query":"Miami","cityHint":"Miami","metroHint":""},"lodging":{"mentioned":false,"nameOrAddress":"","kindHint":""},"schedule":{"mode":"recurring","rangeStart":"2028-01-01","rangeEnd":"2028-12-31","frequency":"daily","tripLengthDays":0},"outbound":{"timeWindow":"any","preferredAirlines":[],"carrierRequired":false,"carrierMentioned":false,"directOnly":false},"return":{"timeWindow":"any","preferredAirlines":[],"carrierRequired":false,"carrierMentioned":false,"directOnly":false},"traveler":{"passengers":1,"cabinClass":"Economy"}}`, cal)
}

// ParseScenarioPrompt parses a creative multi-date travel prompt into a ScenarioTemplate
// via the LLM gateway with a 60-second Valkey reading cache.
func ParseScenarioPrompt(ctx context.Context, prompt string) (*ScenarioTemplate, error) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return nil, &IntentValidationError{
			Message:               "Scenario prompt cannot be empty",
			MissingFields:         []string{"origin", "destination", "schedule"},
			ClarificationQuestion: "Describe your trip origin, destination, dates (or date pattern), and any meeting/lodging details.",
		}
	}

	loc, tzName := userTimezoneFromContext(ctx)
	refTime := nowFunc().In(loc)
	localDate := refTime.Format("2006-01-02")

	kv := kvStoreFromContext(ctx)
	var cacheKey string
	if kv != nil {
		cacheKey = scenarioReadingCacheKey(trimmed, localDate, tzName)
		cached, err := kv.GetValue(cacheKey)
		if err != nil {
			return nil, fmt.Errorf("%w: scenario reading read failed: %v", ErrCacheUnavailable, err)
		}
		if cached != "" {
			var tmpl ScenarioTemplate
			if unmarshalErr := json.Unmarshal([]byte(cached), &tmpl); unmarshalErr == nil {
				normalizeScenarioTemplate(&tmpl, trimmed)
				return &tmpl, nil
			}
		}
	}

	tmpl, err := parseScenarioWithGateway(ctx, trimmed, refTime, tzName)
	if err != nil {
		return nil, err
	}

	if kv != nil && cacheKey != "" {
		if raw, err := json.Marshal(tmpl); err == nil {
			if setErr := kv.SetValue(cacheKey, string(raw), scenarioReadingCacheTTL); setErr != nil {
				return nil, fmt.Errorf("%w: scenario reading write failed: %v", ErrCacheUnavailable, setErr)
			}
		}
	}

	return tmpl, nil
}

func parseScenarioWithGateway(ctx context.Context, prompt string, refTime time.Time, tzName string) (*ScenarioTemplate, error) {
	sessionID := chatSessionIDFromContext(ctx)
	gw := GatewayFromContext(ctx)

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, scenarioParseTotalBudget)
		defer cancel()
	}

	sysPrompt := buildScenarioSystemPrompt(refTime, tzName)
	resp, err := gw.Execute(ctx, GatewayRequest{
		ChatSessionID: sessionID,
		SystemPrompt:  sysPrompt,
		Prompt:        prompt,
		Schema:        scenarioTemplateSchema,
		Timeout:       scenarioParseAttemptBudget,
		MaxTokens:     scenarioParseMaxTokens,
	})
	if err != nil {
		if errors.Is(err, ErrSchemaValidation) {
			return nil, fmt.Errorf("%w: %v", ErrLLMInvalidOutput, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrLLMUnavailable, err)
	}
	if resp == nil || len(resp.RawJSON) == 0 {
		return nil, fmt.Errorf("%w: empty gateway response", ErrLLMInvalidOutput)
	}

	var tmpl ScenarioTemplate
	if unmarshalErr := json.Unmarshal(resp.RawJSON, &tmpl); unmarshalErr == nil {
		normalizeScenarioTemplate(&tmpl, prompt)
		return &tmpl, nil
	} else {
		repairResp, repairErr := gw.Execute(ctx, GatewayRequest{
			ChatSessionID: sessionID,
			SystemPrompt:  sysPrompt,
			Prompt: fmt.Sprintf(
				"Your previous JSON output could not be decoded (%v). Return ONLY valid JSON matching the scenario template schema for this query: %s",
				unmarshalErr,
				prompt,
			),
			Schema:    scenarioTemplateSchema,
			Timeout:   scenarioParseAttemptBudget,
			MaxTokens: scenarioParseMaxTokens,
		})
		if repairErr != nil {
			if errors.Is(repairErr, ErrSchemaValidation) {
				return nil, fmt.Errorf("%w: repair attempt failed: %v", ErrLLMInvalidOutput, repairErr)
			}
			return nil, fmt.Errorf("%w: repair attempt failed: %v", ErrLLMUnavailable, repairErr)
		}
		if repairResp == nil || len(repairResp.RawJSON) == 0 {
			return nil, fmt.Errorf("%w: empty repair response", ErrLLMInvalidOutput)
		}
		var repaired ScenarioTemplate
		if err2 := json.Unmarshal(repairResp.RawJSON, &repaired); err2 != nil {
			return nil, fmt.Errorf("%w: %v", ErrLLMInvalidOutput, err2)
		}
		normalizeScenarioTemplate(&repaired, prompt)
		return &repaired, nil
	}
}

func normalizeScenarioTemplate(tmpl *ScenarioTemplate, prompt string) {
	if tmpl == nil {
		return
	}
	tmpl.RawPrompt = prompt
	normalizePlaceSpec(&tmpl.Origin)
	normalizePlaceSpec(&tmpl.Destination)
	if tmpl.AnchorEvent != nil {
		tmpl.AnchorEvent.Title = strings.TrimSpace(tmpl.AnchorEvent.Title)
		normalizePlaceSpec(&tmpl.AnchorEvent.Location)
		tmpl.AnchorEvent.StartTimeLocal = strings.TrimSpace(tmpl.AnchorEvent.StartTimeLocal)
		tmpl.AnchorEvent.EndTimeLocal = strings.TrimSpace(tmpl.AnchorEvent.EndTimeLocal)
		tmpl.AnchorEvent.TimezoneHint = strings.TrimSpace(tmpl.AnchorEvent.TimezoneHint)
	}
	tmpl.Lodging.NameOrAddress = strings.TrimSpace(tmpl.Lodging.NameOrAddress)
	tmpl.Lodging.KindHint = strings.ToLower(strings.TrimSpace(tmpl.Lodging.KindHint))
	if tmpl.Lodging.NameOrAddress != "" {
		tmpl.Lodging.Mentioned = true
	}
	tmpl.Schedule.Mode = strings.ToLower(strings.TrimSpace(tmpl.Schedule.Mode))
	tmpl.Schedule.Frequency = strings.ToLower(strings.TrimSpace(tmpl.Schedule.Frequency))
	if tmpl.Schedule.Mode != "recurring" &&
		((len(tmpl.Schedule.AnchorDays) > 0 && tmpl.Schedule.AnchorMonth > 0) || len(tmpl.Schedule.AnchorDates) > 0) {
		tmpl.Schedule.Mode = "anchor_loop"
	}
	tmpl.Outbound.PreferredAirlines = normalizePreferredAirlines(tmpl.Outbound.PreferredAirlines)
	tmpl.Return.PreferredAirlines = normalizePreferredAirlines(tmpl.Return.PreferredAirlines)
	if len(tmpl.Outbound.PreferredAirlines) > 0 {
		tmpl.Outbound.CarrierMentioned = true
	}
	if len(tmpl.Return.PreferredAirlines) > 0 {
		tmpl.Return.CarrierMentioned = true
	}
	if tmpl.Traveler.Passengers <= 0 {
		tmpl.Traveler.Passengers = 1
	}
	if strings.TrimSpace(tmpl.Traveler.CabinClass) == "" {
		tmpl.Traveler.CabinClass = "Economy"
	}
}

func normalizePlaceSpec(p *ScenarioPlaceSpec) {
	if p == nil {
		return
	}
	p.Query = strings.TrimSpace(p.Query)
	p.CityHint = strings.TrimSpace(p.CityHint)
	p.MetroHint = strings.ToUpper(strings.TrimSpace(p.MetroHint))
	p.Country = strings.TrimSpace(p.Country)
}

// ScenarioExpandOptions configures deterministic scenario expansion.
type ScenarioExpandOptions struct {
	MaxScenarios        int
	ReturnCarrierPolicy string // "" | "match_outbound" | "any"
}

// PrepareScenarioSearch parses a ScenarioSearchRequest and deterministically validates
// and expands it into concrete candidate trips and deduplicated flight legs.
func PrepareScenarioSearch(ctx context.Context, req ScenarioSearchRequest) (*ExpandedScenarioSet, error) {
	if req.ChatSessionID != "" {
		ctx = WithChatSessionID(ctx, req.ChatSessionID)
	}
	if req.Timezone != "" {
		ctx = WithUserTimezone(ctx, req.Timezone)
	}

	tmpl, err := ParseScenarioPrompt(ctx, req.Prompt)
	if err != nil {
		return nil, err
	}

	loc, _ := userTimezoneFromContext(ctx)
	refTime := nowFunc().In(loc)

	expanded, err := ExpandScenarioTemplate(tmpl, refTime, ScenarioExpandOptions{
		MaxScenarios:        req.MaxScenarios,
		ReturnCarrierPolicy: req.ReturnCarrierPolicy,
	})
	if err != nil {
		return nil, err
	}

	if req.IncludeLegPlans {
		if planner := defaultLegPlannerFactory(ctx); planner != nil {
			AttachScenarioLegPlans(ctx, expanded, planner)
		}
	}
	return expanded, nil
}

// ExpandScenarioTemplate deterministically resolves locations, timezones, calendar dates,
// scenario bounds, ambiguities, and validated per-leg FlightSearchIntents.
func ExpandScenarioTemplate(tmpl *ScenarioTemplate, refTime time.Time, opts ScenarioExpandOptions) (*ExpandedScenarioSet, error) {
	if tmpl == nil {
		return nil, &IntentValidationError{
			Message:               "Scenario template is empty",
			MissingFields:         []string{"origin", "destination", "schedule"},
			ClarificationQuestion: "Where are you traveling from and to, and on which dates?",
		}
	}

	// Guard against small-model hallucinations that copy the traveler's home/origin
	// address into lodging when no stay was actually named.
	if tmpl.Lodging.Mentioned && strings.TrimSpace(tmpl.Origin.Query) != "" &&
		strings.EqualFold(strings.TrimSpace(tmpl.Lodging.NameOrAddress), strings.TrimSpace(tmpl.Origin.Query)) {
		tmpl.Lodging = ScenarioLodgingSpec{}
	}

	maxScenarios := normalizeMaxScenarios(opts.MaxScenarios)
	returnPolicy := strings.ToLower(strings.TrimSpace(opts.ReturnCarrierPolicy))
	if returnPolicy != "" && returnPolicy != "match_outbound" && returnPolicy != "any" {
		return nil, &IntentValidationError{
			Message:       fmt.Sprintf("Unsupported returnCarrierPolicy %q", opts.ReturnCarrierPolicy),
			InvalidFields: map[string]string{"returnCarrierPolicy": "Must be match_outbound or any"},
		}
	}

	var missing []string
	invalid := make(map[string]string)

	originHub, originMissing, originErr := resolveScenarioHub(tmpl.Origin)
	if originMissing {
		missing = append(missing, "origin")
	} else if originErr != "" {
		invalid["origin"] = originErr
	}

	destHub, destMissing, destErr := resolveScenarioHub(tmpl.Destination)
	if destMissing {
		missing = append(missing, "destination")
	} else if destErr != "" {
		invalid["destination"] = destErr
	}

	if originHub.Code != "" && destHub.Code != "" && strings.EqualFold(originHub.Code, destHub.Code) {
		invalid["destination"] = fmt.Sprintf("Origin and destination cannot be in the same metro area (%s)", originHub.Code)
	}

	if len(missing) > 0 || len(invalid) > 0 {
		return nil, &IntentValidationError{
			Message:               buildValidationSummary(missing, invalid),
			MissingFields:         missing,
			InvalidFields:         invalid,
			ClarificationQuestion: buildScenarioClarification(missing, invalid),
		}
	}

	originLoc := loadLocationOrUTC(originHub.IANATimezone)
	destLoc := loadLocationOrUTC(destHub.IANATimezone)
	todayOrigin := calendarDate(refTime.In(originLoc))

	datePairs, err := expandScenarioSchedule(tmpl.Schedule, todayOrigin, maxScenarios)
	if err != nil {
		return nil, err
	}

	returnRule, carrierAssumptions := resolveReturnCarrierRule(tmpl.Outbound, tmpl.Return, returnPolicy)

	candidates := make([]ScenarioCandidate, 0, len(datePairs))
	for _, pair := range datePairs {
		outStr := pair.OutboundDate.Format("2006-01-02")
		retStr := pair.ReturnDate.Format("2006-01-02")
		anchorStr := pair.AnchorDate.Format("2006-01-02")

		if pair.OutboundDate.Before(todayOrigin) {
			return nil, &IntentValidationError{
				Message: fmt.Sprintf("Expanded outbound date %s is in the past (today in %s is %s)", outStr, originHub.IANATimezone, todayOrigin.Format("2006-01-02")),
				InvalidFields: map[string]string{
					"schedule": fmt.Sprintf("Outbound date %s is in the past", outStr),
				},
				ClarificationQuestion: "One or more expanded travel dates are already in the past. Which upcoming dates would you like to compare?",
			}
		}

		outIntent := FlightSearchIntent{
			Origin:            originHub.Code,
			OriginCity:        originHub.City,
			Destination:       destHub.Code,
			DestinationCity:   destHub.City,
			DepartureDate:     outStr,
			TripType:          "oneway",
			CabinClass:        tmpl.Traveler.CabinClass,
			MaxPrice:          tmpl.Traveler.MaxPriceUSD,
			DirectOnly:        tmpl.Outbound.DirectOnly,
			Passengers:        tmpl.Traveler.Passengers,
			CarryOnBags:       tmpl.Traveler.CarryOnBags,
			CheckedBags:       tmpl.Traveler.CheckedBags,
			PreferredAirlines: append([]string(nil), tmpl.Outbound.PreferredAirlines...),
			MaxStops:          tmpl.Outbound.MaxStops,
			DateMode:          "exact",
			RawPrompt:         tmpl.RawPrompt,
		}
		if err := ValidateFlightSearchIntent(&outIntent, refTime.In(originLoc)); err != nil {
			return nil, err
		}

		retIntent := FlightSearchIntent{
			Origin:            destHub.Code,
			OriginCity:        destHub.City,
			Destination:       originHub.Code,
			DestinationCity:   originHub.City,
			DepartureDate:     retStr,
			TripType:          "oneway",
			CabinClass:        tmpl.Traveler.CabinClass,
			MaxPrice:          tmpl.Traveler.MaxPriceUSD,
			DirectOnly:        returnRule.DirectOnly,
			Passengers:        tmpl.Traveler.Passengers,
			CarryOnBags:       tmpl.Traveler.CarryOnBags,
			CheckedBags:       tmpl.Traveler.CheckedBags,
			PreferredAirlines: append([]string(nil), returnRule.PreferredAirlines...),
			MaxStops:          returnRule.MaxStops,
			DateMode:          "exact",
			RawPrompt:         tmpl.RawPrompt,
		}
		if err := ValidateFlightSearchIntent(&retIntent, refTime.In(destLoc)); err != nil {
			return nil, err
		}

		anchorStartISO, anchorEndISO, anchorErr := resolveAnchorEventISO(tmpl.AnchorEvent, pair.AnchorDate, destLoc)
		if anchorErr != nil {
			return nil, anchorErr
		}

		nights := int(pair.ReturnDate.Sub(pair.OutboundDate).Hours() / 24)
		if nights < 0 {
			nights = 0
		}

		candidates = append(candidates, ScenarioCandidate{
			ID:             outStr + "_" + retStr,
			Label:          fmt.Sprintf("%s → %s", pair.OutboundDate.Format("Mon Jan 2"), pair.ReturnDate.Format("Mon Jan 2")),
			AnchorDate:     anchorStr,
			OutboundIntent: outIntent,
			ReturnIntent:   retIntent,
			LodgingNights:  nights,
			OutboundWindow: formatLegWindowLabel(tmpl.Outbound),
			ReturnWindow:   formatLegWindowLabel(returnRule),
			AnchorStartISO: anchorStartISO,
			AnchorEndISO:   anchorEndISO,
		})
	}

	assumptions := collectScenarioAssumptions(tmpl, carrierAssumptions)
	uniqueLegs := deduplicateScenarioFlightLegs(candidates)

	return &ExpandedScenarioSet{
		Template:         *tmpl,
		Origin:           originHub,
		Destination:      destHub,
		Scenarios:        candidates,
		UniqueFlightLegs: uniqueLegs,
		Assumptions:      assumptions,
	}, nil
}

func normalizeMaxScenarios(requested int) int {
	if requested <= 0 {
		return DefaultMaxScenarios
	}
	if requested > HardMaxScenarios {
		return HardMaxScenarios
	}
	return requested
}

func resolveScenarioHub(place ScenarioPlaceSpec) (ResolvedScenarioHub, bool, string) {
	candidates := buildPlaceLookupCandidates(place)
	if len(candidates) == 0 {
		return ResolvedScenarioHub{}, true, ""
	}

	for _, cand := range candidates {
		code, aps := traveldata.LookupCityGroup(cand)
		if code == "" || len(aps) == 0 {
			continue
		}
		tz := ""
		if res, ok := traveldata.ResolveLocation(code, aps[0].City); ok && res.IANATimezone != "" {
			tz = res.IANATimezone
		}
		if tz == "" {
			for _, ap := range aps {
				if ap.Timezone != "" {
					tz = ap.Timezone
					break
				}
			}
		}
		if tz == "" {
			tz = "UTC"
		}
		query := place.Query
		if query == "" {
			query = cand
		}
		return ResolvedScenarioHub{
			Query:        query,
			Code:         code,
			City:         aps[0].City,
			Airports:     airportCodes(aps),
			IANATimezone: tz,
		}, false, ""
	}

	display := place.Query
	if display == "" {
		display = place.CityHint
	}
	if display == "" {
		display = place.MetroHint
	}
	return ResolvedScenarioHub{}, false, fmt.Sprintf("Could not resolve %q to a supported airport or city", display)
}

func buildPlaceLookupCandidates(place ScenarioPlaceSpec) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if !seen[key] {
			seen[key] = true
			out = append(out, trimmed)
		}
	}

	add(place.MetroHint)
	add(place.CityHint)
	add(place.Query)

	// Walk comma-separated segments right-to-left (skipping 2-letter state/country tokens
	// unless nothing else matches) so "Bronzeville, Chicago, IL" finds "Chicago".
	if strings.Contains(place.Query, ",") {
		parts := strings.Split(place.Query, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			seg := strings.TrimSpace(parts[i])
			if len(seg) <= 2 {
				continue
			}
			add(seg)
		}
	}
	return out
}

type expandedDatePair struct {
	OutboundDate time.Time
	ReturnDate   time.Time
	AnchorDate   time.Time
}

func expandScenarioSchedule(sched ScenarioDateSpec, today time.Time, maxScenarios int) ([]expandedDatePair, error) {
	switch sched.Mode {
	case "", "missing":
		return nil, &IntentValidationError{
			Message:               "Missing travel dates or date schedule",
			MissingFields:         []string{"schedule"},
			ClarificationQuestion: "Which dates or date pattern would you like to compare?",
		}

	case "anchor_loop":
		return expandAnchorLoopSchedule(sched, today, maxScenarios)

	case "explicit_pairs":
		return expandExplicitPairsSchedule(sched, maxScenarios)

	case "recurring":
		return expandRecurringSchedule(sched, maxScenarios)

	default:
		return nil, &IntentValidationError{
			Message:       fmt.Sprintf("Unsupported schedule mode %q", sched.Mode),
			InvalidFields: map[string]string{"schedule": "Unrecognized schedule mode"},
		}
	}
}

func expandAnchorLoopSchedule(sched ScenarioDateSpec, today time.Time, maxScenarios int) ([]expandedDatePair, error) {
	if sched.OutboundDayOffset < -14 || sched.OutboundDayOffset > 14 {
		return nil, &IntentValidationError{
			Message:       fmt.Sprintf("Outbound day offset %d is out of supported range (-14..14)", sched.OutboundDayOffset),
			InvalidFields: map[string]string{"schedule": "Outbound day offset must be between -14 and 14 days"},
		}
	}
	if sched.ReturnDayOffset < -14 || sched.ReturnDayOffset > 30 {
		return nil, &IntentValidationError{
			Message:       fmt.Sprintf("Return day offset %d is out of supported range (-14..30)", sched.ReturnDayOffset),
			InvalidFields: map[string]string{"schedule": "Return day offset must be between -14 and 30 days"},
		}
	}
	if sched.ReturnDayOffset < sched.OutboundDayOffset {
		return nil, &IntentValidationError{
			Message:               "Return day cannot be earlier than outbound day",
			InvalidFields:         map[string]string{"schedule": "Return offset is earlier than outbound offset"},
			ClarificationQuestion: "Your return offset puts the return before the outbound flight—could you clarify the return day?",
		}
	}

	var anchors []time.Time
	if len(sched.AnchorDates) > 0 {
		if len(sched.AnchorDates) > maxScenarios {
			return nil, scenarioCapError(len(sched.AnchorDates), maxScenarios)
		}
		for _, raw := range sched.AnchorDates {
			d, err := time.Parse("2006-01-02", strings.TrimSpace(raw))
			if err != nil {
				return nil, &IntentValidationError{
					Message:       fmt.Sprintf("Invalid anchor date %q (expected YYYY-MM-DD)", raw),
					InvalidFields: map[string]string{"schedule": fmt.Sprintf("Invalid date %q", raw)},
				}
			}
			anchors = append(anchors, d)
		}
	} else {
		if sched.AnchorMonth < 1 || sched.AnchorMonth > 12 || len(sched.AnchorDays) == 0 {
			return nil, &IntentValidationError{
				Message:               "Loop schedule requires a month and list of days",
				MissingFields:         []string{"schedule"},
				ClarificationQuestion: "Which month and days should I evaluate?",
			}
		}
		if len(sched.AnchorDays) > maxScenarios {
			return nil, scenarioCapError(len(sched.AnchorDays), maxScenarios)
		}

		year := sched.AnchorYear
		if year == 0 {
			year = inferAnchorYear(today, sched.AnchorMonth, sched.AnchorDays)
		}
		for _, day := range sched.AnchorDays {
			d, ok := strictCalendarDate(year, time.Month(sched.AnchorMonth), day)
			if !ok {
				return nil, &IntentValidationError{
					Message:               fmt.Sprintf("Invalid calendar date %04d-%02d-%02d", year, sched.AnchorMonth, day),
					InvalidFields:         map[string]string{"schedule": fmt.Sprintf("%04d-%02d-%02d is not a valid calendar date", year, sched.AnchorMonth, day)},
					ClarificationQuestion: fmt.Sprintf("%04d-%02d-%02d doesn't exist on the calendar—which dates did you mean?", year, sched.AnchorMonth, day),
				}
			}
			anchors = append(anchors, d)
		}
	}

	pairs := make([]expandedDatePair, 0, len(anchors))
	for _, anchor := range anchors {
		pairs = append(pairs, expandedDatePair{
			OutboundDate: anchor.AddDate(0, 0, sched.OutboundDayOffset),
			ReturnDate:   anchor.AddDate(0, 0, sched.ReturnDayOffset),
			AnchorDate:   anchor,
		})
	}
	return pairs, nil
}

func expandExplicitPairsSchedule(sched ScenarioDateSpec, maxScenarios int) ([]expandedDatePair, error) {
	if len(sched.ExplicitPairs) == 0 {
		return nil, &IntentValidationError{
			Message:               "No travel date pairs provided",
			MissingFields:         []string{"schedule"},
			ClarificationQuestion: "Which travel date pairs would you like me to check?",
		}
	}
	if len(sched.ExplicitPairs) > maxScenarios {
		return nil, scenarioCapError(len(sched.ExplicitPairs), maxScenarios)
	}

	pairs := make([]expandedDatePair, 0, len(sched.ExplicitPairs))
	for _, p := range sched.ExplicitPairs {
		outD, err := time.Parse("2006-01-02", strings.TrimSpace(p.OutboundDate))
		if err != nil {
			return nil, &IntentValidationError{
				Message:       fmt.Sprintf("Invalid outboundDate %q", p.OutboundDate),
				InvalidFields: map[string]string{"schedule": fmt.Sprintf("Invalid outboundDate %q", p.OutboundDate)},
			}
		}
		retStr := strings.TrimSpace(p.ReturnDate)
		if retStr == "" {
			retStr = strings.TrimSpace(p.OutboundDate)
		}
		retD, err := time.Parse("2006-01-02", retStr)
		if err != nil {
			return nil, &IntentValidationError{
				Message:       fmt.Sprintf("Invalid returnDate %q", p.ReturnDate),
				InvalidFields: map[string]string{"schedule": fmt.Sprintf("Invalid returnDate %q", p.ReturnDate)},
			}
		}
		if retD.Before(outD) {
			return nil, &IntentValidationError{
				Message:       fmt.Sprintf("Return date %s cannot be before outbound date %s", retStr, p.OutboundDate),
				InvalidFields: map[string]string{"schedule": "Return date precedes outbound date"},
			}
		}
		anchorD := outD
		if rawA := strings.TrimSpace(p.AnchorDate); rawA != "" {
			parsedA, err := time.Parse("2006-01-02", rawA)
			if err != nil {
				return nil, &IntentValidationError{
					Message:       fmt.Sprintf("Invalid anchorDate %q", p.AnchorDate),
					InvalidFields: map[string]string{"schedule": fmt.Sprintf("Invalid anchorDate %q", p.AnchorDate)},
				}
			}
			anchorD = parsedA
		}
		pairs = append(pairs, expandedDatePair{
			OutboundDate: outD,
			ReturnDate:   retD,
			AnchorDate:   anchorD,
		})
	}
	return pairs, nil
}

func expandRecurringSchedule(sched ScenarioDateSpec, maxScenarios int) ([]expandedDatePair, error) {
	rangeStart := strings.TrimSpace(sched.RangeStart)
	rangeEnd := strings.TrimSpace(sched.RangeEnd)
	if rangeStart == "" && rangeEnd == "" && sched.AnchorYear >= 1970 && sched.AnchorYear <= 2100 && sched.AnchorMonth == 0 {
		rangeStart = fmt.Sprintf("%04d-01-01", sched.AnchorYear)
		rangeEnd = fmt.Sprintf("%04d-12-31", sched.AnchorYear)
	}
	startD, err := time.Parse("2006-01-02", rangeStart)
	if err != nil {
		return nil, &IntentValidationError{
			Message:               "Recurring schedule requires a valid start date (YYYY-MM-DD)",
			MissingFields:         []string{"schedule"},
			ClarificationQuestion: "What date range would you like to evaluate (start and end dates)?",
		}
	}
	endD, err := time.Parse("2006-01-02", rangeEnd)
	if err != nil || endD.Before(startD) {
		return nil, &IntentValidationError{
			Message:               "Recurring schedule requires a valid end date on or after the start date",
			InvalidFields:         map[string]string{"schedule": "Invalid recurring end date"},
			ClarificationQuestion: "What end date should I use for this date range?",
		}
	}

	freq := sched.Frequency
	if freq == "" {
		freq = "daily"
	}
	allowedWeekdays := parseDaysOfWeekFilter(sched.DaysOfWeek)

	tripDays := sched.TripLengthDays
	if tripDays < 0 || tripDays > 30 {
		tripDays = 0
	}

	// Fast bound check for daily loops spanning huge ranges (e.g. a full year).
	totalSpanDays := int(endD.Sub(startD).Hours()/24) + 1
	if freq == "daily" && len(allowedWeekdays) == 0 && totalSpanDays > maxScenarios {
		return nil, scenarioCapError(totalSpanDays, maxScenarios)
	}

	var pairs []expandedDatePair
	matched := 0
	for d := startD; !d.After(endD); d = d.AddDate(0, 0, 1) {
		if !matchesRecurringDay(d, freq, startD.Weekday(), allowedWeekdays) {
			continue
		}
		matched++
		if matched > maxScenarios {
			// Count remaining span conservatively to explain why it was rejected.
			return nil, scenarioCapError(matched, maxScenarios)
		}
		retD := d.AddDate(0, 0, tripDays)
		pairs = append(pairs, expandedDatePair{
			OutboundDate: d,
			ReturnDate:   retD,
			AnchorDate:   retD,
		})
	}
	if len(pairs) == 0 {
		return nil, &IntentValidationError{
			Message:               "No travel dates matched that recurring pattern",
			InvalidFields:         map[string]string{"schedule": "No dates matched the recurring schedule"},
			ClarificationQuestion: "No dates matched that schedule—could you provide specific dates?",
		}
	}
	return pairs, nil
}

func scenarioCapError(count, maxScenarios int) *IntentValidationError {
	return &IntentValidationError{
		Message: fmt.Sprintf("That request expands to at least %d candidate trips, which exceeds the limit of %d scenarios per search", count, maxScenarios),
		InvalidFields: map[string]string{
			"schedule": fmt.Sprintf("Scenario count exceeds maximum of %d", maxScenarios),
		},
		ClarificationQuestion: fmt.Sprintf("I can compare up to %d candidate trip dates at a time (your prompt expands to %d+). Which specific dates should I focus on?", maxScenarios, count),
	}
}

func inferAnchorYear(today time.Time, month int, days []int) int {
	year := today.Year()
	maxDay := 0
	for _, d := range days {
		if d > maxDay {
			maxDay = d
		}
	}
	if candidate, ok := strictCalendarDate(year, time.Month(month), maxDay); ok && !candidate.Before(today) {
		return year
	}
	return year + 1
}

func strictCalendarDate(year int, month time.Month, day int) (time.Time, bool) {
	if year < 1970 || year > 2100 || month < time.January || month > time.December || day < 1 || day > 31 {
		return time.Time{}, false
	}
	d := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	if d.Year() != year || d.Month() != month || d.Day() != day {
		return time.Time{}, false
	}
	return d, true
}

func calendarDate(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func loadLocationOrUTC(iana string) *time.Location {
	if iana != "" {
		if loc, err := time.LoadLocation(iana); err == nil {
			return loc
		}
	}
	return time.UTC
}

var weekdayAliases = map[string]time.Weekday{
	"sun": time.Sunday, "sunday": time.Sunday,
	"mon": time.Monday, "monday": time.Monday,
	"tue": time.Tuesday, "tues": time.Tuesday, "tuesday": time.Tuesday,
	"wed": time.Wednesday, "wednesday": time.Wednesday,
	"thu": time.Thursday, "thur": time.Thursday, "thurs": time.Thursday, "thursday": time.Thursday,
	"fri": time.Friday, "friday": time.Friday,
	"sat": time.Saturday, "saturday": time.Saturday,
}

func parseDaysOfWeekFilter(days []string) map[time.Weekday]bool {
	if len(days) == 0 {
		return nil
	}
	out := make(map[time.Weekday]bool, len(days))
	for _, raw := range days {
		if wd, ok := weekdayAliases[strings.ToLower(strings.TrimSpace(raw))]; ok {
			out[wd] = true
		}
	}
	return out
}

func matchesRecurringDay(d time.Time, freq string, anchorWeekday time.Weekday, allowed map[time.Weekday]bool) bool {
	if len(allowed) > 0 && !allowed[d.Weekday()] {
		return false
	}
	switch freq {
	case "weekdays":
		return d.Weekday() >= time.Monday && d.Weekday() <= time.Friday
	case "weekends":
		return d.Weekday() == time.Saturday || d.Weekday() == time.Sunday
	case "weekly":
		if len(allowed) > 0 {
			return true
		}
		return d.Weekday() == anchorWeekday
	default:
		return true
	}
}

func resolveReturnCarrierRule(outbound, ret ScenarioLegRule, policy string) (ScenarioLegRule, []ScenarioAssumption) {
	resolved := ret
	var assumptions []ScenarioAssumption

	switch policy {
	case "match_outbound":
		if len(outbound.PreferredAirlines) > 0 {
			resolved.PreferredAirlines = append([]string(nil), outbound.PreferredAirlines...)
			resolved.CarrierRequired = outbound.CarrierRequired
			assumptions = append(assumptions, ScenarioAssumption{
				Field:       "return.preferredAirlines",
				Assumption:  fmt.Sprintf("Restricted return flights to %s to match outbound.", strings.Join(outbound.PreferredAirlines, ", ")),
				Alternative: "Set returnCarrierPolicy=\"any\" to compare all airlines on the return.",
			})
		}
		return resolved, assumptions
	case "any":
		resolved.PreferredAirlines = nil
		resolved.CarrierRequired = false
		assumptions = append(assumptions, ScenarioAssumption{
			Field:       "return.preferredAirlines",
			Assumption:  "Searching all airlines on the return leg per returnCarrierPolicy=\"any\".",
			Alternative: "Set returnCarrierPolicy=\"match_outbound\" to restrict return to outbound carrier(s).",
		})
		return resolved, assumptions
	}

	if len(outbound.PreferredAirlines) > 0 && !ret.CarrierMentioned && len(ret.PreferredAirlines) == 0 {
		assumptions = append(assumptions, ScenarioAssumption{
			Field:       "return.preferredAirlines",
			Assumption:  fmt.Sprintf("Return carrier was not specified; outbound prefers %s while return searches all airlines.", strings.Join(outbound.PreferredAirlines, ", ")),
			Alternative: fmt.Sprintf("Set returnCarrierPolicy=\"match_outbound\" to restrict return flights to %s as well.", strings.Join(outbound.PreferredAirlines, ", ")),
		})
	}
	return resolved, assumptions
}

func resolveAnchorEventISO(ev *AnchorEventSpec, anchorDate time.Time, destLoc *time.Location) (string, string, error) {
	if ev == nil {
		return "", "", nil
	}
	loc := destLoc
	if ev.TimezoneHint != "" {
		if hinted, ok := parseTimezoneHint(ev.TimezoneHint); ok {
			loc = hinted
		}
	}

	formatLocal := func(hhmm string) (string, error) {
		if strings.TrimSpace(hhmm) == "" {
			return "", nil
		}
		parts := strings.Split(strings.TrimSpace(hhmm), ":")
		if len(parts) != 2 {
			return "", &IntentValidationError{
				Message:       fmt.Sprintf("Invalid anchor event time %q (expected HH:MM)", hhmm),
				InvalidFields: map[string]string{"anchorEvent": fmt.Sprintf("Invalid time %q", hhmm)},
			}
		}
		h, errH := strconv.Atoi(parts[0])
		m, errM := strconv.Atoi(parts[1])
		if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
			return "", &IntentValidationError{
				Message:       fmt.Sprintf("Invalid anchor event time %q (expected 24h HH:MM)", hhmm),
				InvalidFields: map[string]string{"anchorEvent": fmt.Sprintf("Invalid time %q", hhmm)},
			}
		}
		dt := time.Date(anchorDate.Year(), anchorDate.Month(), anchorDate.Day(), h, m, 0, 0, loc)
		return dt.Format(time.RFC3339), nil
	}

	startISO, err := formatLocal(ev.StartTimeLocal)
	if err != nil {
		return "", "", err
	}
	endISO, err := formatLocal(ev.EndTimeLocal)
	if err != nil {
		return "", "", err
	}
	return startISO, endISO, nil
}

var tzHintToIANA = map[string]string{
	"EST": "America/New_York", "EDT": "America/New_York", "ET": "America/New_York",
	"CST": "America/Chicago", "CDT": "America/Chicago", "CT": "America/Chicago",
	"MST": "America/Denver", "MDT": "America/Denver", "MT": "America/Denver",
	"PST": "America/Los_Angeles", "PDT": "America/Los_Angeles", "PT": "America/Los_Angeles",
	"GMT": "Europe/London", "UTC": "UTC",
}

func parseTimezoneHint(hint string) (*time.Location, bool) {
	trimmed := strings.TrimSpace(hint)
	if trimmed == "" {
		return nil, false
	}
	if iana, ok := tzHintToIANA[strings.ToUpper(trimmed)]; ok {
		if loc, err := time.LoadLocation(iana); err == nil {
			return loc, true
		}
	}
	if loc, err := time.LoadLocation(trimmed); err == nil {
		return loc, true
	}
	return nil, false
}

func formatLegWindowLabel(rule ScenarioLegRule) string {
	var parts []string
	if rule.TimeWindow != "" && rule.TimeWindow != "any" {
		parts = append(parts, rule.TimeWindow)
	}
	if rule.EarliestDepLocal != "" {
		parts = append(parts, "dep >= "+rule.EarliestDepLocal)
	}
	if rule.LatestArrLocal != "" {
		parts = append(parts, "arr <= "+rule.LatestArrLocal)
	}
	return strings.Join(parts, ", ")
}

func collectScenarioAssumptions(tmpl *ScenarioTemplate, extra []ScenarioAssumption) []ScenarioAssumption {
	out := make([]ScenarioAssumption, 0, len(tmpl.Ambiguities)+len(extra)+1)
	seenField := make(map[string]bool)

	for _, a := range extra {
		if a.Field != "" {
			seenField[a.Field] = true
		}
		out = append(out, a)
	}

	if !tmpl.Lodging.Mentioned && !seenField["lodging"] {
		// Lodging is opt-in: we never invent a hotel, and never add a nightly rate the
		// traveler did not ask for. This assumption is what the solver UI renders.
		seenField["lodging"] = true
		out = append(out, ScenarioAssumption{
			Field:       "lodging",
			Assumption:  "No lodging cost assumed: the request named no place to stay.",
			Alternative: "Name a hotel or apartment to include nightly rates.",
		})
	}

	if tmpl.Lodging.Mentioned && (tmpl.Lodging.KindHint == "" || tmpl.Lodging.KindHint == "unknown") && !seenField["lodging"] {
		seenField["lodging"] = true
		out = append(out, ScenarioAssumption{
			Field:       "lodging",
			Assumption:  fmt.Sprintf("Lodging %q is not yet verified as a hotel vs. residential stay; no nightly hotel cost is added until place resolution.", tmpl.Lodging.NameOrAddress),
			Alternative: "Provide hotel pricing or confirm whether accommodation is already covered.",
		})
	}

	for _, amb := range tmpl.Ambiguities {
		if amb.Field != "" && seenField[amb.Field] {
			continue
		}
		if amb.Field != "" {
			seenField[amb.Field] = true
		}
		out = append(out, ScenarioAssumption{
			Field:       amb.Field,
			Assumption:  amb.DefaultAssumption,
			Alternative: amb.Question,
		})
	}

	return out
}

// deduplicateScenarioFlightLegs extracts the unique flight legs across all candidate scenarios
// in deterministic scenario-priority order.
func deduplicateScenarioFlightLegs(candidates []ScenarioCandidate) []FlightSearchIntent {
	if len(candidates) == 0 {
		return []FlightSearchIntent{}
	}
	legCacheKeys := make(map[string]bool)
	var flightLegs []FlightSearchIntent
	for _, val := range candidates {
		isOutboundIntentEmpty := strings.TrimSpace(val.OutboundIntent.Origin) == "" || strings.TrimSpace(val.OutboundIntent.Destination) == ""
		isReturnIntentEmpty := strings.TrimSpace(val.ReturnIntent.Origin) == "" || strings.TrimSpace(val.ReturnIntent.Destination) == ""
		if isOutboundIntentEmpty && isReturnIntentEmpty {
			continue
		}

		if !isOutboundIntentEmpty && !legCacheKeys[LegCacheKeyForIntent(&val.OutboundIntent)] {
			legCacheKeys[LegCacheKeyForIntent(&val.OutboundIntent)] = true
			flightLegs = append(flightLegs, val.OutboundIntent)
		}
		if !isReturnIntentEmpty && !legCacheKeys[LegCacheKeyForIntent(&val.ReturnIntent)] {
			legCacheKeys[LegCacheKeyForIntent(&val.ReturnIntent)] = true
			flightLegs = append(flightLegs, val.ReturnIntent)
		}
	}
	return flightLegs
}

func buildScenarioClarification(missing []string, invalid map[string]string) string {
	if msg, ok := invalid["origin"]; ok {
		return msg + ". Which city or airport are you departing from?"
	}
	if msg, ok := invalid["destination"]; ok {
		return msg + ". Which city or airport are you traveling to?"
	}
	for _, m := range missing {
		switch m {
		case "origin":
			return "Which city, neighborhood, or airport are you departing from?"
		case "destination":
			return "Which destination city, address, or airport are you heading to?"
		}
	}
	return "Please clarify your origin, destination, and travel dates."
}

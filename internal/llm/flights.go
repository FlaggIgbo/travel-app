package llm

import (
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"strings"
	"time"
)

// FlightResult represents a single flight offer displayed in Kayak style.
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
	KayakURL                string   `json:"kayakUrl"`
	LLMRecommendationReason string   `json:"llmRecommendationReason"`
	Tags                    []string `json:"tags"` // "Cheapest", "Best", "Quickest", "AI Pick"
}

// FlightSearchIntent captures structured criteria extracted from natural language prompts.
type FlightSearchIntent struct {
	Origin            string   `json:"origin"`
	OriginCity        string   `json:"originCity,omitempty"`
	Destination       string   `json:"destination"`
	DestinationCity   string   `json:"destinationCity,omitempty"`
	DepartureDate     string   `json:"departureDate"`
	ReturnDate        string   `json:"returnDate,omitempty"`
	CabinClass        string   `json:"cabinClass"`
	TripType          string   `json:"tripType"` // "roundtrip", "oneway"
	MaxPrice          float64  `json:"maxPrice,omitempty"`
	DirectOnly        bool     `json:"directOnly"`
	PreferredAirlines []string `json:"preferredAirlines,omitempty"`
	MaxStops          int      `json:"maxStops,omitempty"`
	FlexibleDates     bool     `json:"flexibleDates"`
	RawPrompt         string   `json:"rawPrompt"`
}

// LLMSearchRequest is the input payload for an AI flight search.
type LLMSearchRequest struct {
	Prompt        string  `json:"prompt"`
	Origin        string  `json:"origin,omitempty"`
	Destination   string  `json:"destination,omitempty"`
	DepartureDate string  `json:"departureDate,omitempty"`
	ReturnDate    string  `json:"returnDate,omitempty"`
	CabinClass    string  `json:"cabinClass,omitempty"`
	MaxPrice      float64 `json:"maxPrice,omitempty"`
	DirectOnly    bool    `json:"directOnly,omitempty"`
}

// LLMSearchResponse contains structured results, LLM reasoning, and suggested follow-ups.
type LLMSearchResponse struct {
	QueryIntent       FlightSearchIntent `json:"queryIntent"`
	Results           []FlightResult     `json:"results"`
	Summary           string             `json:"summary"`
	Reasoning         string             `json:"reasoning"`
	SuggestedFollowUps []string           `json:"suggestedFollowUps"`
}

// ----------------------------------------------------------------------
// LLM Pipeline Function Stubs & TODOs
// ----------------------------------------------------------------------

// ParseNaturalLanguagePrompt analyzes free-form user text and converts it into
// structured flight search parameters (FlightSearchIntent).
//
// TODO(llm-parser):
//  1. Connect to an LLM provider (e.g. Google Gemini 1.5/2.0 Flash or OpenAI GPT-4o-mini).
//  2. Provide system prompt with schema enforcement (Structured Outputs / JSON Mode):
//     - Extract departure and destination cities/airports.
//     - Resolve colloquial names (e.g. "NYC" -> ["JFK", "EWR", "LGA"], "Tokyo" -> ["HND", "NRT"]).
//     - Resolve relative dates (e.g. "next Friday", "in 2 weeks", "Memorial Day weekend")
//       against current wall-clock reference time.
//     - Parse budget caps ("under $800"), cabin constraints ("business class"),
//       and layover tolerances.
//  3. Validate extracted fields and set safe defaults when optional fields are omitted.
func ParseNaturalLanguagePrompt(ctx context.Context, prompt string) (*FlightSearchIntent, error) {
	// TODO: Replace this heuristic fallback stub with real LLM inference client.
	// Example client call:
	//   resp, err := geminiClient.GenerateContent(ctx,
	//       gemini.Text("Extract FlightSearchIntent from prompt: " + prompt),
	//       gemini.WithJSONSchema(FlightSearchIntentSchema),
	//   )

	intent := &FlightSearchIntent{
		RawPrompt:     prompt,
		CabinClass:    "Economy",
		TripType:      "roundtrip",
		DirectOnly:    false,
		DepartureDate: time.Now().AddDate(0, 1, 0).Format("2006-01-02"),
		ReturnDate:    time.Now().AddDate(0, 1, 7).Format("2006-01-02"),
	}

	lower := strings.ToLower(prompt)

	// Simple heuristic extraction for mock/stub demonstration
	if strings.Contains(lower, "business") {
		intent.CabinClass = "Business"
	} else if strings.Contains(lower, "first") {
		intent.CabinClass = "First"
	} else if strings.Contains(lower, "premium") {
		intent.CabinClass = "Premium Economy"
	}

	if strings.Contains(lower, "nonstop") || strings.Contains(lower, "direct") {
		intent.DirectOnly = true
	}

	if strings.Contains(lower, "one-way") || strings.Contains(lower, "oneway") {
		intent.TripType = "oneway"
		intent.ReturnDate = ""
	}

	// Airport detection stub
	cityAirports := map[string]string{
		"new york": "JFK", "nyc": "JFK", "jfk": "JFK", "london": "LHR", "lhr": "LHR",
		"tokyo": "HND", "hnd": "HND", "san francisco": "SFO", "sfo": "SFO",
		"chicago": "ORD", "ord": "ORD", "los angeles": "LAX", "lax": "LAX",
		"miami": "MIA", "mia": "MIA", "paris": "CDG", "cdg": "CDG",
	}

	for word, code := range cityAirports {
		if strings.Contains(lower, "to "+word) || strings.Contains(lower, "into "+word) {
			intent.Destination = code
		} else if strings.Contains(lower, "from "+word) || strings.Contains(lower, "out of "+word) {
			intent.Origin = code
		}
	}

	if intent.Origin == "" {
		intent.Origin = "JFK"
	}
	if intent.Destination == "" {
		intent.Destination = "LHR"
	}

	return intent, nil
}

// SearchAirlineAggregators queries external flight data sources (Kayak, Skyscanner,
// Amadeus, or airline MCP servers).
//
// TODO(aggregator-integration):
//  1. Implement client adapter for Kayak RapidAPI, Skyscanner Live Pricing, or Amadeus Flight Offers.
//  2. Alternatively, invoke MCP tool 'flights-search' in an agentic loop.
//  3. Normalize disparate provider responses into standard FlightResult slice.
//  4. Add Redis / in-memory cache to respect rate limits and reduce latency.
func SearchAirlineAggregators(ctx context.Context, intent *FlightSearchIntent) ([]FlightResult, error) {
	// TODO: Replace simulated results with live API calls.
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
	// TODO: Replace with real LLM reasoning call.
	summary := fmt.Sprintf(
		"Analyzed flight options from %s to %s for %s. Found %d itineraries meeting your criteria.",
		intent.Origin, intent.Destination, intent.DepartureDate, len(flights),
	)

	reasoning := fmt.Sprintf(
		"The top recommendation balances price and convenience with a direct connection on %s, saving approximately 3 hours compared to connecting options.",
		flights[0].Airline,
	)

	followUps := []string{
		fmt.Sprintf("Would you like to explore flying out ±1 day from %s to see lower fares?", intent.DepartureDate),
		"Would you consider nearby alternate airports?",
		"Should I alert you if prices on this route drop below average?",
	}

	return &LLMSearchResponse{
		QueryIntent:       *intent,
		Results:           flights,
		Summary:           summary,
		Reasoning:         reasoning,
		SuggestedFollowUps: followUps,
	}, nil
}

// ExecuteLLMFlightSearch orchestrates the entire AI flight search lifecycle:
// prompt parsing -> aggregator querying -> LLM ranking & explanation.
func ExecuteLLMFlightSearch(ctx context.Context, req LLMSearchRequest) (*LLMSearchResponse, error) {
	var intent *FlightSearchIntent
	var err error

	if strings.TrimSpace(req.Prompt) != "" {
		intent, err = ParseNaturalLanguagePrompt(ctx, req.Prompt)
		if err != nil {
			return nil, fmt.Errorf("failed to parse flight prompt: %w", err)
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
			TripType:      "roundtrip",
		}
	}

	// Apply overrides if explicitly provided in request
	if req.Origin != "" {
		intent.Origin = strings.ToUpper(req.Origin)
	}
	if req.Destination != "" {
		intent.Destination = strings.ToUpper(req.Destination)
	}
	if req.DepartureDate != "" {
		intent.DepartureDate = req.DepartureDate
	}
	if req.ReturnDate != "" {
		intent.ReturnDate = req.ReturnDate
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

	// Fallback sensible defaults
	if intent.Origin == "" {
		intent.Origin = "JFK"
	}
	if intent.Destination == "" {
		intent.Destination = "SFO"
	}
	if intent.DepartureDate == "" {
		intent.DepartureDate = time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	}
	if intent.CabinClass == "" {
		intent.CabinClass = "Economy"
	}

	// Query aggregators
	candidates, err := SearchAirlineAggregators(ctx, intent)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch flight candidates: %w", err)
	}

	// Rank and synthesize with LLM
	return RankAndExplainWithLLM(ctx, intent, candidates)
}

// Helper: build direct Kayak URL for user convenience
func buildKayakSearchURL(origin, dest, depDate, retDate, cabin string) string {
	base := fmt.Sprintf("https://www.kayak.com/flights/%s-%s/%s", origin, dest, depDate)
	if retDate != "" {
		base += "/" + retDate
	}
	v := url.Values{}
	v.Set("sort", "bestflight_a")
	if strings.EqualFold(cabin, "business") {
		v.Set("fs", "cabin=b")
	} else if strings.EqualFold(cabin, "first") {
		v.Set("fs", "cabin=f")
	} else if strings.EqualFold(cabin, "premium economy") {
		v.Set("fs", "cabin=p")
	}
	return base + "?" + v.Encode()
}

// generateRealisticMockFlights produces realistic Kayak-style candidate flights
// matching the specified intent so the UI is fully functional right away.
func generateRealisticMockFlights(intent *FlightSearchIntent) []FlightResult {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))

	type carrierPreset struct {
		Name string
		Code string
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

	cityNames := map[string]string{
		"JFK": "New York", "EWR": "New York / Newark", "LGA": "New York",
		"SFO": "San Francisco", "LAX": "Los Angeles", "ORD": "Chicago",
		"LHR": "London", "CDG": "Paris", "HND": "Tokyo", "NRT": "Tokyo",
		"MIA": "Miami", "SEA": "Seattle", "BOS": "Boston",
	}

	originCity := cityNames[intent.Origin]
	if originCity == "" {
		originCity = intent.Origin
	}
	destCity := cityNames[intent.Destination]
	if destCity == "" {
		destCity = intent.Destination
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

	kayakLink := buildKayakSearchURL(intent.Origin, intent.Destination, intent.DepartureDate, intent.ReturnDate, intent.CabinClass)

	// 1. Direct "Best" option
	dlPrice := float64(int(carriers[0].BasePrice*cabinMultiplier + float64(r.Intn(40) - 20)))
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
		BookingLink:             kayakLink,
		KayakURL:                kayakLink,
		LLMRecommendationReason: "Best overall balance: Nonstop, highly rated on-time arrival, free Wi-Fi and seat selection included.",
		Tags:                    []string{"Best", "AI Pick"},
	})

	// 2. Direct "Cheapest" option
	jbPrice := float64(int(carriers[3].BasePrice*cabinMultiplier - float64(r.Intn(30) + 10)))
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
		BookingLink:             kayakLink,
		KayakURL:                kayakLink,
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
		BookingLink:             kayakLink,
		KayakURL:                kayakLink,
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
			BookingLink:             kayakLink,
			KayakURL:                kayakLink,
			LLMRecommendationReason: "Budget 1-stop option: 1h 25m layover at Dallas/Fort Worth, saving $75 compared to direct.",
			Tags:                    []string{"Budget Option"},
		})
	}

	return results
}

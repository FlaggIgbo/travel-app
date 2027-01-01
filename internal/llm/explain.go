package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	flightExplainAttemptTimeout = 12 * time.Second
	flightExplainBudget         = 18 * time.Second
	maxFlightsInExplainContext  = 5
)

const flightExplainSystemPrompt = `You are a flight trade-off analyst. Given a validated flight search intent and pre-ranked flight options (already scored with bag fees, loyalty waivers, and credit card rewards), explain the trade-offs concisely.
Return ONLY a valid JSON object matching the schema.
Rules:
- Ground every claim strictly in the provided JSON data. NEVER invent prices, bag fees, lounge access, or schedules that are not present in the input.
- In "summary", write 1 concise sentence summarizing the best option and count of options.
- In "reasoning", write 2-3 sentences comparing the top options' trade-offs (base fare vs effective price after bags/rewards, stops/duration, loyalty perks, recommended card, and budget delta if maxPrice > 0).
- In "suggestedFollowUps", provide 2-3 specific, actionable follow-up search prompts tailored to this route, date, budget, or cabin.`

var flightExplanationSchema = &JSONSchema{
	Type:        "object",
	Description: "Grounded trade-off explanation and contextual follow-up prompts for ranked flights",
	Properties: map[string]Property{
		"summary":            {Type: "string", Description: "1 sentence executive summary of the ranked flight options"},
		"reasoning":          {Type: "string", Description: "2-3 sentence trade-off explanation grounded in the ranked flight data"},
		"suggestedFollowUps": {Type: "array", Description: "2-3 tailored follow-up search prompts", Items: &Property{Type: "string"}},
	},
	Required: []string{"summary", "reasoning", "suggestedFollowUps"},
}

type flightExplanationPayload struct {
	Summary            string   `json:"summary"`
	Reasoning          string   `json:"reasoning"`
	SuggestedFollowUps []string `json:"suggestedFollowUps"`
}

// FlightExplanation captures the generated flight trade-off explanation plus whether it degraded to a deterministic fallback.
type FlightExplanation struct {
	Summary            string   `json:"summary"`
	Reasoning          string   `json:"reasoning"`
	SuggestedFollowUps []string `json:"suggestedFollowUps"`
	Degraded           bool     `json:"degraded,omitempty"`
}

type explainFlightFact struct {
	ID                  string   `json:"id"`
	Airline             string   `json:"airline"`
	AirlineCode         string   `json:"airlineCode,omitempty"`
	Origin              string   `json:"origin"`
	Destination         string   `json:"destination"`
	Duration            string      `json:"duration,omitempty"`
	Stops               int         `json:"stops"`
	Legs                []FlightLeg `json:"legs,omitempty"`
	Price               float64     `json:"price"`
	Currency            string   `json:"currency,omitempty"`
	EffectivePrice      float64  `json:"effectivePrice,omitempty"`
	EstimatedBagFee     float64  `json:"estimatedBagFee,omitempty"`
	BagFeeSavings       float64  `json:"bagFeeSavings,omitempty"`
	CardRewardsValueUSD float64  `json:"cardRewardsValueUsd,omitempty"`
	RecommendedCard     string   `json:"recommendedCard,omitempty"`
	LoyaltyTierMatched  string   `json:"loyaltyTierMatched,omitempty"`
	LoyaltyPerks        []string `json:"loyaltyPerks,omitempty"`
	WithinBudget        *bool    `json:"withinBudget,omitempty"`
	BudgetDeltaUSD      float64  `json:"budgetDeltaUsd,omitempty"`
	Tags                []string `json:"tags,omitempty"`
}

// ExplainRankedFlightsWithLLM generates a grounded trade-off explanation
// and contextual follow-up prompts from the pre-ranked flights via the LLM gateway.
// If the LLM call fails after fares have already been fetched and ranked, it degrades
// gracefully to a concise factual fallback instead of discarding bookable flights.
func ExplainRankedFlightsWithLLM(ctx context.Context, intent *FlightSearchIntent, ranked []FlightResult, source string) FlightExplanation {
	fallback := deterministicFlightExplanation(intent, ranked, source)

	// Skip LLM narration when there are no priced/route candidates or FlightClaw is disconnected.
	if len(ranked) == 0 || source == "not_connected" {
		return fallback
	}

	limit := len(ranked)
	if limit > maxFlightsInExplainContext {
		limit = maxFlightsInExplainContext
	}
	facts := make([]explainFlightFact, 0, limit)
	for _, f := range ranked[:limit] {
		facts = append(facts, explainFlightFact{
			ID:                  f.ID,
			Airline:             f.Airline,
			AirlineCode:         f.AirlineCode,
			Origin:              f.Origin,
			Destination:         f.Destination,
			Duration:            f.Duration,
			Stops:               f.Stops,
			Legs:                f.Legs,
			Price:               f.Price,
			Currency:            f.Currency,
			EffectivePrice:      f.EffectivePrice,
			EstimatedBagFee:     f.EstimatedBagFee,
			BagFeeSavings:       f.BagFeeSavings,
			CardRewardsValueUSD: f.CardRewardsValueUSD,
			RecommendedCard:     f.RecommendedCard,
			LoyaltyTierMatched:  f.LoyaltyTierMatched,
			LoyaltyPerks:        f.LoyaltyPerks,
			WithinBudget:        f.WithinBudget,
			BudgetDeltaUSD:      f.BudgetDeltaUSD,
			Tags:                f.Tags,
		})
	}

	inputDoc := map[string]any{
		"intent": map[string]any{
			"origin":        intent.Origin,
			"destination":   intent.Destination,
			"departureDate": intent.DepartureDate,
			"returnDate":    intent.ReturnDate,
			"tripType":      intent.TripType,
			"cabinClass":    intent.CabinClass,
			"maxPrice":      intent.MaxPrice,
			"directOnly":    intent.DirectOnly,
			"passengers":    intent.Passengers,
			"carryOnBags":   intent.CarryOnBags,
			"checkedBags":   intent.CheckedBags,
		},
		"source":     source,
		"totalCount": len(ranked),
		"topOptions": facts,
	}
	rawInput, err := json.Marshal(inputDoc)
	if err != nil {
		fallback.Degraded = true
		return fallback
	}

	explainCtx := ctx
	if _, hasDeadline := explainCtx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		explainCtx, cancel = context.WithTimeout(explainCtx, flightExplainBudget)
		defer cancel()
	}

	gw := GatewayFromContext(explainCtx)
	resp, gwErr := gw.Execute(explainCtx, GatewayRequest{
		ChatSessionID: chatSessionIDFromContext(ctx),
		SystemPrompt:  flightExplainSystemPrompt,
		Prompt:        "Analyze these ranked flight options and return the JSON explanation:\n" + string(rawInput),
		Schema:        flightExplanationSchema,
		Timeout:       flightExplainAttemptTimeout,
	})
	if gwErr != nil || resp == nil || len(resp.RawJSON) == 0 {
		fallback.Degraded = true
		return fallback
	}

	var parsed flightExplanationPayload
	if err := json.Unmarshal(resp.RawJSON, &parsed); err != nil {
		fallback.Degraded = true
		return fallback
	}

	summary := strings.TrimSpace(parsed.Summary)
	reasoning := strings.TrimSpace(parsed.Reasoning)
	var followUps []string
	for _, fu := range parsed.SuggestedFollowUps {
		if cleaned := strings.TrimSpace(fu); cleaned != "" {
			followUps = append(followUps, cleaned)
		}
	}
	if summary == "" || reasoning == "" {
		fallback.Degraded = true
		return fallback
	}
	if len(followUps) == 0 {
		followUps = fallback.SuggestedFollowUps
	}

	return FlightExplanation{
		Summary:            summary,
		Reasoning:          reasoning,
		SuggestedFollowUps: followUps,
		Degraded:           false,
	}
}

func deterministicFlightExplanation(intent *FlightSearchIntent, flights []FlightResult, source string) FlightExplanation {
	if source == "not_connected" {
		return FlightExplanation{
			Summary:   fmt.Sprintf("Ready to search %s → %s on %s. Connect FlightClaw to load live fares.", intent.Origin, intent.Destination, intent.DepartureDate),
			Reasoning: "Live flight results require a connected FlightClaw account so we only show real, bookable flights rather than synthetic estimates.",
		}
	}

	summary := fmt.Sprintf(
		"Found %d option(s) from %s to %s for %s.",
		len(flights), intent.Origin, intent.Destination, intent.DepartureDate,
	)
	if strings.EqualFold(intent.TripType, "roundtrip") && intent.ReturnDate != "" {
		summary = fmt.Sprintf(
			"Found %d round-trip option(s) from %s to %s (%s – %s).",
			len(flights), intent.Origin, intent.Destination, intent.DepartureDate, intent.ReturnDate,
		)
	}
	if source == "route_directory" {
		if strings.EqualFold(intent.TripType, "roundtrip") && intent.ReturnDate != "" {
			summary = fmt.Sprintf("Found %d valid round-trip operating route(s) for %s ⇄ %s (%s – %s).", len(flights), intent.Origin, intent.Destination, intent.DepartureDate, intent.ReturnDate)
		} else {
			summary = fmt.Sprintf("Found %d valid operating route(s) for %s → %s on %s.", len(flights), intent.Origin, intent.Destination, intent.DepartureDate)
		}
	}

	reasoning := "No matching flights were returned for these dates and filters. Try adjacent dates or nearby airports."
	if len(flights) > 0 {
		top := flights[0]
		if top.Price > 0 {
			hasKnownAirline := top.Airline != "" && !strings.EqualFold(top.Airline, "Airline")
			carrierPart := ""
			if hasKnownAirline {
				carrierPart = " on " + top.Airline
			}
			totalStops := totalFlightStops(top)
			stopPart := ""
			if totalStops == 0 {
				stopPart = " nonstop"
			} else if totalStops > 0 {
				stopPart = fmt.Sprintf(" with %d stop(s)", totalStops)
			}
			reasoning = fmt.Sprintf("Top ranked option%s%s starts at %.0f %s.", carrierPart, stopPart, top.Price, top.Currency)
			if top.EffectivePrice > 0 && top.EffectivePrice != top.Price {
				reasoning += fmt.Sprintf(" Effective price after bags and card rewards: %.0f %s.", top.EffectivePrice, top.Currency)
			}
			if top.BagFeeSavings > 0 && top.LoyaltyTierMatched != "" {
				reasoning += fmt.Sprintf(" %s waives $%.0f in checked bag fees.", top.LoyaltyTierMatched, top.BagFeeSavings)
			}
			if top.RecommendedCard != "" && top.CardRewardsValueUSD > 0 {
				reasoning += fmt.Sprintf(" Paying with %s earns ~$%.0f in rewards.", top.RecommendedCard, top.CardRewardsValueUSD)
			}
		} else {
			reasoning = fmt.Sprintf(
				"Showing %d real operating airline route(s) for %s → %s (without live prices). Connect FlightClaw for live fares or click any route to check live prices on KAYAK.",
				len(flights), intent.Origin, intent.Destination,
			)
		}
	}

	return FlightExplanation{
		Summary:   summary,
		Reasoning: reasoning,
		SuggestedFollowUps: []string{
			fmt.Sprintf("Check %s to %s one day earlier or later than %s", intent.Origin, intent.Destination, intent.DepartureDate),
			fmt.Sprintf("Compare nonstop-only flights from %s to %s", intent.Origin, intent.Destination),
		},
	}
}

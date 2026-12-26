package llm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestExplainRankedFlightsWithLLM_UsesDynamicGroundedLLMOutput(t *testing.T) {
	origGw := DefaultGateway()
	t.Cleanup(func() { SetDefaultGateway(origGw) })

	mockProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			return &ProviderResult{
				Content: `{
					"summary": "American Airlines AA 118 is your best value from ORD to JFK at $287 effective cost.",
					"reasoning": "Although Delta is $15 cheaper upfront, your AAdvantage Platinum status waives the $35 checked bag fee and paying with Amex Platinum earns ~$23 in points.",
					"suggestedFollowUps": [
						"Compare ORD to LGA on the same date",
						"Show Business Class fares under $600"
					]
				}`,
			}, nil
		},
	}
	SetDefaultGateway(NewGateway(WithProviders(mockProvider)))

	intent := &FlightSearchIntent{
		Origin:        "ORD",
		Destination:   "JFK",
		DepartureDate: "2027-02-15",
		TripType:      "oneway",
		CabinClass:    "Economy",
		CheckedBags:   1,
	}
	ranked := []FlightResult{
		{
			ID:                  "aa-118",
			Airline:             "American Airlines",
			AirlineCode:         "AA",
			Origin:              "ORD",
			Destination:         "JFK",
			Stops:               0,
			Price:               310,
			Currency:            "USD",
			EffectivePrice:      286.75,
			BagFeeSavings:       35,
			LoyaltyTierMatched:  "AAdvantage Platinum",
			RecommendedCard:     "American Express Platinum",
			CardRewardsValueUSD: 23.25,
		},
	}

	exp := ExplainRankedFlightsWithLLM(context.Background(), intent, ranked, "flightclaw")
	if exp.Degraded {
		t.Fatalf("expected non-degraded LLM explanation")
	}
	if !strings.Contains(exp.Summary, "AA 118") {
		t.Fatalf("expected dynamic LLM summary, got %q", exp.Summary)
	}
	if !strings.Contains(exp.Reasoning, "AAdvantage Platinum") {
		t.Fatalf("expected loyalty trade-off in reasoning, got %q", exp.Reasoning)
	}
	if len(exp.SuggestedFollowUps) != 2 || !strings.Contains(exp.SuggestedFollowUps[0], "LGA") {
		t.Fatalf("expected dynamic follow-ups, got %v", exp.SuggestedFollowUps)
	}
}

func TestExplainRankedFlightsWithLLM_DegradesGracefullyWhenLLMUnavailable(t *testing.T) {
	origGw := DefaultGateway()
	t.Cleanup(func() { SetDefaultGateway(origGw) })

	failingProvider := &staticMockProvider{
		name:  "gemini",
		model: "gemini-3.5-flash-lite",
		handler: func(attempt int) (*ProviderResult, error) {
			return nil, errors.New("provider timeout")
		},
	}
	SetDefaultGateway(NewGateway(
		WithProviders(failingProvider),
		WithRetryBackoff(1*time.Millisecond),
	))

	intent := &FlightSearchIntent{
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureDate: "2027-03-10",
		TripType:      "oneway",
	}
	ranked := []FlightResult{
		{
			ID:                  "ba-178",
			Airline:             "British Airways",
			Stops:               0,
			Price:               540,
			Currency:            "USD",
			EffectivePrice:      499.50,
			RecommendedCard:     "American Express Platinum",
			CardRewardsValueUSD: 40.50,
		},
	}

	// Must NOT fail or discard ranked fares — must degrade gracefully with factual fallback.
	exp := ExplainRankedFlightsWithLLM(context.Background(), intent, ranked, "flightclaw")
	if !exp.Degraded {
		t.Fatalf("expected degraded=true when LLM provider fails")
	}
	if !strings.Contains(exp.Reasoning, "British Airways") || !strings.Contains(exp.Reasoning, "540 USD") {
		t.Fatalf("expected factual fallback reasoning, got %q", exp.Reasoning)
	}
}

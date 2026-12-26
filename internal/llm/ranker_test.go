package llm

import (
	"testing"

	"travel-app/internal/db"
)

func TestRankFlights_LoyaltyBagWaiverAndCardRewardsChangeWinner(t *testing.T) {
	intent := &FlightSearchIntent{
		Origin:        "ORD",
		Destination:   "JFK",
		DepartureDate: "2027-02-15",
		TripType:      "oneway",
		CabinClass:    "Economy",
		Passengers:    1,
		CheckedBags:   1,
		MaxPrice:      350,
	}

	profile := UserTravelProfile{
		LoyaltyStatuses: []db.LoyaltyStatus{
			{AirlineCode: "AA", ProgramName: "AAdvantage", Tier: "Platinum"},
		},
		PaymentCards: []db.PaymentCard{
			{CardSlug: "chase_sapphire_preferred", IsDefault: true},
			{CardSlug: "amex_platinum", IsDefault: false}, // 5x on flights * 1.5 cpp = 7.5% return
		},
	}

	candidates := []FlightResult{
		{
			ID:           "dl-cheap",
			Airline:      "Delta Air Lines",
			AirlineCode:  "DL",
			FlightNumber: "DL 401",
			Origin:       "ORD",
			Destination:  "JFK",
			Duration:     "2h 25m",
			Stops:        0,
			Price:        295,
			Currency:     "USD",
		},
		{
			ID:           "aa-loyalty",
			Airline:      "American Airlines",
			AirlineCode:  "AA",
			FlightNumber: "AA 118",
			Origin:       "ORD",
			Destination:  "JFK",
			Duration:     "2h 20m",
			Stops:        0,
			Price:        310,
			Currency:     "USD",
		},
	}

	ranked := RankFlights(intent, candidates, profile)
	if len(ranked) != 2 {
		t.Fatalf("expected 2 ranked flights, got %d", len(ranked))
	}

	// AA costs $15 more upfront, but AA Platinum waives the $35 checked bag fee,
	// making AA cheaper in effective price and better overall!
	if ranked[0].ID != "aa-loyalty" {
		t.Fatalf("expected AA loyalty flight to rank first, got %s (AA eff=%.2f score=%.2f vs DL eff=%.2f score=%.2f)",
			ranked[0].ID, ranked[1].EffectivePrice, ranked[1].RankScore, ranked[0].EffectivePrice, ranked[0].RankScore)
	}
	if ranked[0].EstimatedBagFee != 0 || ranked[0].BagFeeSavings != 35 {
		t.Fatalf("expected AA checked bag waived ($35 savings), got fee=%.2f savings=%.2f", ranked[0].EstimatedBagFee, ranked[0].BagFeeSavings)
	}
	if ranked[0].RecommendedCard != "American Express Platinum" {
		t.Fatalf("expected Amex Platinum to be recommended as highest-earning flight card, got %q", ranked[0].RecommendedCard)
	}
	if ranked[0].CardRewardsValueUSD <= 0 {
		t.Fatalf("expected positive card rewards value, got %.2f", ranked[0].CardRewardsValueUSD)
	}
	if ranked[0].WithinBudget == nil || !*ranked[0].WithinBudget {
		t.Fatalf("expected AA flight to be marked within budget, got %+v", ranked[0].WithinBudget)
	}
	if ranked[1].EstimatedBagFee != 35 {
		t.Fatalf("expected Delta flight to include $35 checked bag fee, got %.2f", ranked[1].EstimatedBagFee)
	}
}

func TestRankFlights_SoftBudgetAnnotatesNearBudgetInsteadOfHiding(t *testing.T) {
	intent := &FlightSearchIntent{
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureDate: "2027-03-10",
		TripType:      "oneway",
		CabinClass:    "Economy",
		Passengers:    1,
		MaxPrice:      500,
	}

	candidates := []FlightResult{
		{ID: "over-far", Airline: "British Airways", AirlineCode: "BA", Duration: "7h 00m", Stops: 0, Price: 650, Currency: "USD"},
		{ID: "over-near", Airline: "Virgin Atlantic", AirlineCode: "VS", Duration: "7h 10m", Stops: 0, Price: 520, Currency: "USD"},
	}

	ranked := RankFlights(intent, candidates, UserTravelProfile{})
	if len(ranked) != 2 {
		t.Fatalf("expected near-budget offers to remain visible (soft budget), got %d", len(ranked))
	}
	if ranked[0].ID != "over-near" {
		t.Fatalf("expected nearer-budget flight first, got %s", ranked[0].ID)
	}
	if ranked[0].WithinBudget == nil || *ranked[0].WithinBudget {
		t.Fatalf("expected WithinBudget=false for $520 vs $500 cap")
	}
	if ranked[0].BudgetDeltaUSD != 20 {
		t.Fatalf("expected BudgetDeltaUSD=20, got %.2f", ranked[0].BudgetDeltaUSD)
	}
}

func TestRankFlights_UnpricedRouteDirectoryPrefersLoyaltyAndNonstop(t *testing.T) {
	intent := &FlightSearchIntent{
		Origin:        "ORD",
		Destination:   "LHR",
		DepartureDate: "2027-04-01",
		TripType:      "oneway",
	}
	profile := UserTravelProfile{
		LoyaltyStatuses: []db.LoyaltyStatus{
			{AirlineCode: "UA", ProgramName: "MileagePlus", Tier: "Premier Gold"},
		},
	}
	candidates := []FlightResult{
		{ID: "ba-1stop", Airline: "British Airways", AirlineCode: "BA", Duration: "10h 15m", Stops: 1, Price: 0},
		{ID: "ua-nonstop", Airline: "United Airlines", AirlineCode: "UA", Duration: "7h 45m", Stops: 0, Price: 0},
	}

	ranked := RankFlights(intent, candidates, profile)
	if ranked[0].ID != "ua-nonstop" {
		t.Fatalf("expected loyalty nonstop route first, got %s", ranked[0].ID)
	}
	if ranked[0].LoyaltyTierMatched == "" {
		t.Fatalf("expected LoyaltyTierMatched populated on UA route")
	}
}

func TestRankFlights_RoundTripAccountsForReturnLegStopsAndDuration(t *testing.T) {
	intent := &FlightSearchIntent{
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureDate: "2027-06-10",
		ReturnDate:    "2027-06-17",
		TripType:      "roundtrip",
	}
	candidates := []FlightResult{
		{
			ID:       "slow-return-2stops",
			Airline:  "Airline A",
			Origin:   "JFK",
			Duration: "7h 00m",
			Stops:    0,
			Price:    600,
			Currency: "USD",
			Legs: []FlightLeg{
				{Origin: "JFK", Destination: "LHR", Duration: "7h 00m", Stops: 0},
				{Origin: "LHR", Destination: "JFK", Duration: "12h 00m", Stops: 2},
			},
		},
		{
			ID:       "clean-nonstop-rt",
			Airline:  "Airline B",
			Origin:   "JFK",
			Duration: "7h 15m",
			Stops:    0,
			Price:    610,
			Currency: "USD",
			Legs: []FlightLeg{
				{Origin: "JFK", Destination: "LHR", Duration: "7h 15m", Stops: 0},
				{Origin: "LHR", Destination: "JFK", Duration: "7h 45m", Stops: 0},
			},
		},
	}

	ranked := RankFlights(intent, candidates, UserTravelProfile{})
	if len(ranked) != 2 {
		t.Fatalf("expected 2 results, got %d", len(ranked))
	}
	if ranked[0].ID != "clean-nonstop-rt" {
		t.Fatalf("expected clean nonstop round-trip to rank first despite $10 higher fare, got %s", ranked[0].ID)
	}
	hasQuickest := false
	for _, tag := range ranked[0].Tags {
		if tag == "Quickest" {
			hasQuickest = true
		}
	}
	if !hasQuickest {
		t.Fatalf("expected Quickest tag on shorter total round-trip duration, got %v", ranked[0].Tags)
	}
}

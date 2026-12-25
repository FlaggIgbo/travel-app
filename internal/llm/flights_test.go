package llm

import (
	"context"
	"strings"
	"testing"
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
	resp, err := ExecuteLLMFlightSearchWithSearcher(context.Background(), LLMSearchRequest{
		Origin:        "LGA",
		Destination:   "MDW",
		DepartureDate: "2026-12-19",
		CarryOnBags:   1,
		CheckedBags:   2,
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

	resp, err := ExecuteLLMFlightSearchWithSearcher(context.Background(), LLMSearchRequest{
		Prompt:        "flights from NYC to ORD on 2026-12-19",
		Origin:        "NYC",
		Destination:   "ORD",
		DepartureDate: "2026-12-19",
		TripType:      "oneway",
		Passengers:    1,
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.QueryIntent.TripType != "oneway" || resp.QueryIntent.ReturnDate != "" {
		t.Fatalf("expected oneway with empty returnDate, got tripType=%q returnDate=%q", resp.QueryIntent.TripType, resp.QueryIntent.ReturnDate)
	}
	if strings.Contains(resp.PartnerURL, "/2026-12-19/") {
		t.Fatalf("expected one-way KAYAK URL without return date, got %q", resp.PartnerURL)
	}

	// Also verify when TripType is omitted, DepartureDate set, ReturnDate empty, and prompt doesn't mention round-trip.
	respImplicit, err := ExecuteLLMFlightSearchWithSearcher(context.Background(), LLMSearchRequest{
		Prompt:        "flights from NYC to ORD on 2026-12-19",
		Origin:        "NYC",
		Destination:   "ORD",
		DepartureDate: "2026-12-19",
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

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

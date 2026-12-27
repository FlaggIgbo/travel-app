package traveldata

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"travel-app/internal/db"
)

func TestResolveCityAirports(t *testing.T) {
	chi := ResolveCityAirports("CHI")
	if len(chi) != 2 || chi[0].Code != "ORD" || chi[1].Code != "MDW" {
		t.Fatalf("expected CHI -> [ORD, MDW], got %+v", chi)
	}

	nyc := ResolveCityAirports("NYC")
	if len(nyc) != 3 || nyc[0].Code != "JFK" || nyc[1].Code != "LGA" || nyc[2].Code != "EWR" {
		t.Fatalf("expected NYC -> [JFK, LGA, EWR], got %+v", nyc)
	}

	if got := PrimaryAirportForCity("chicago"); got != "ORD" {
		t.Fatalf("expected PrimaryAirportForCity(chicago) == ORD, got %q", got)
	}
}

func TestLookupFlight(t *testing.T) {
	fixedNow := time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)

	res, ok := LookupFlight("DL 112", fixedNow)
	if !ok {
		t.Fatal("expected DL 112 to resolve")
	}
	if res.AirlineCode != "DL" || res.AirlineName != "Delta Air Lines" {
		t.Fatalf("unexpected airline: %+v", res)
	}
	if res.Origin != "JFK" || res.Destination != "LHR" {
		t.Fatalf("expected JFK -> LHR, got %s -> %s", res.Origin, res.Destination)
	}
	if res.DepartureTime != "2026-12-09 19:30" {
		t.Fatalf("unexpected departure time: %q", res.DepartureTime)
	}
	if res.ArrivalTime != "2026-12-10 02:40" {
		t.Fatalf("unexpected arrival time: %q", res.ArrivalTime)
	}

	airlineOnly, ok := LookupFlight("UA", fixedNow)
	if !ok || airlineOnly.AirlineName != "United Airlines" || airlineOnly.Origin == "" || airlineOnly.Destination == "" {
		t.Fatalf("expected UA airline-only lookup to succeed, got %+v (ok=%v)", airlineOnly, ok)
	}

	if _, ok := LookupFlight("ZZ999", fixedNow); ok {
		t.Fatal("expected unknown airline ZZ999 to return false")
	}
}

func TestLookupFlightWithDateOrder(t *testing.T) {
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("failed to load America/New_York: %v", err)
	}
	fixedNow := time.Date(2026, 12, 8, 12, 0, 0, 0, nyLoc)

	// Build a mock FlightAware HTML page with:
	// - 2026-12-07: LAX -> LAS
	// - 2026-12-09 (tomorrow): LGA -> ORD (11:36 EST -> 13:15 CST)
	// - 2026-12-10: LGA -> ORD
	dec07Dep := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC).Unix()
	dec07Arr := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC).Unix()
	dec09Dep := time.Date(2026, 12, 9, 11, 36, 0, 0, nyLoc).Unix()
	dec09Arr := dec09Dep + 2*3600 + 39*60
	dec10Dep := time.Date(2026, 12, 10, 12, 0, 0, 0, nyLoc).Unix()
	dec10Arr := dec10Dep + 2*3600 + 30*60

	mockHTML := fmt.Sprintf(`<html><script>var trackpollBootstrap = {
		"flights": {
			"AAL2388:0": {
				"activityLog": {
					"flights": [
						{
							"origin": {"TZ": ":America/New_York", "iata": "LGA", "friendlyName": "LaGuardia", "friendlyLocation": "New York, NY"},
							"destination": {"TZ": ":America/Chicago", "iata": "ORD", "friendlyName": "Chicago O'Hare Intl", "friendlyLocation": "Chicago, IL"},
							"gateDepartureTimes": {"scheduled": %d},
							"gateArrivalTimes": {"scheduled": %d}
						},
						{
							"origin": {"TZ": ":America/New_York", "iata": "LGA", "friendlyName": "LaGuardia", "friendlyLocation": "New York, NY"},
							"destination": {"TZ": ":America/Chicago", "iata": "ORD", "friendlyName": "Chicago O'Hare Intl", "friendlyLocation": "Chicago, IL"},
							"gateDepartureTimes": {"scheduled": %d},
							"gateArrivalTimes": {"scheduled": %d}
						},
						{
							"origin": {"TZ": ":America/Los_Angeles", "iata": "LAX", "friendlyName": "Los Angeles Intl", "friendlyLocation": "Los Angeles, CA"},
							"destination": {"TZ": ":America/Los_Angeles", "iata": "LAS", "friendlyName": "Harry Reid Intl", "friendlyLocation": "Las Vegas, NV"},
							"gateDepartureTimes": {"scheduled": %d},
							"gateArrivalTimes": {"scheduled": %d}
						}
					]
				}
			}
		}
	};</script></html>`, dec10Dep, dec10Arr, dec09Dep, dec09Arr, dec07Dep, dec07Arr)

	fetcher := func(ctx context.Context, icaoIdent string) (string, error) {
		if icaoIdent != "AAL2388" {
			return "", fmt.Errorf("unexpected ident %s", icaoIdent)
		}
		return mockHTML, nil
	}

	// 1. Exact date match (2026-12-10)
	res1, ok := lookupFlightWithDate(context.Background(), "AA 2388", "2026-12-10", fixedNow, fetcher)
	if !ok {
		t.Fatal("expected step 1 exact date lookup to succeed")
	}
	if res1.Origin != "LGA" || res1.Destination != "ORD" || res1.Source != "FlightAware" {
		t.Fatalf("unexpected step 1 result: %+v", res1)
	}
	if res1.DepartureTime != "2026-12-10 12:00" {
		t.Fatalf("expected 2026-12-10 12:00, got %q", res1.DepartureTime)
	}
	if res1.OriginTimezone != "ET" || res1.DestinationTimezone != "CT" {
		t.Fatalf("expected ET -> CT timezones, got %q -> %q", res1.OriginTimezone, res1.DestinationTimezone)
	}

	// 2. Date outside FlightAware window (2026-12-14) -> falls back to tomorrow (2026-12-09) schedule shifted to 2026-12-14
	res2, ok := lookupFlightWithDate(context.Background(), "AA 2388", "2026-12-14", fixedNow, fetcher)
	if !ok {
		t.Fatal("expected step 2 tomorrow schedule lookup to succeed")
	}
	if res2.Origin != "LGA" || res2.Destination != "ORD" || res2.Source != "FlightAware (tomorrow schedule)" {
		t.Fatalf("unexpected step 2 result: %+v", res2)
	}
	if res2.DepartureTime != "2026-12-14 11:36" {
		t.Fatalf("expected 2026-12-14 11:36, got %q", res2.DepartureTime)
	}

	// 3. FlightAware error -> falls back to local stub (still respecting requested date)
	failingFetcher := func(ctx context.Context, icaoIdent string) (string, error) {
		return "", errors.New("network error")
	}
	res3, ok := lookupFlightWithDate(context.Background(), "AA 2388", "2026-12-14", fixedNow, failingFetcher)
	if !ok {
		t.Fatal("expected step 3 local stub fallback to succeed")
	}
	if res3.Source != "OpenFlights / OpenTravelData / flightsfrom" {
		t.Fatalf("expected local stub source, got %q", res3.Source)
	}
	if res3.DepartureTime[:10] != "2026-12-14" {
		t.Fatalf("expected stub fallback to preserve requested date 2026-12-14, got %q", res3.DepartureTime)
	}
}

func TestResolveFlightBenefits(t *testing.T) {
	baBronze := db.LoyaltyStatus{
		AirlineCode:  "BA",
		AirlineName:  "British Airways",
		ProgramName:  "The British Airways Club",
		Tier:         "Bronze",
		Alliance:     "oneworld",
		AllianceTier: "oneworld_ruby",
	}

	// 1. BA Bronze on AA flight -> oneworld Ruby reciprocity
	b1 := ResolveFlightBenefits("American Airlines", "AA 2388", "Economy", "O", "", []db.LoyaltyStatus{baBronze})
	if b1.MatchType != "alliance" || b1.MatchedAirlineCode != "BA" || b1.AllianceTier != "oneworld_ruby" {
		t.Fatalf("expected alliance match with BA Bronze, got %+v", b1)
	}
	if b1.CheckedBags != 1 {
		t.Fatalf("expected 1 free checked bag, got %d", b1.CheckedBags)
	}
	if !strings.Contains(b1.SeatSelection, "24h") {
		t.Fatalf("expected 24h seat selection note, got %q", b1.SeatSelection)
	}

	// 2. Per-booking override ("none") disables profile status
	b2 := ResolveFlightBenefits("American Airlines", "AA 2388", "Economy", "Basic Economy", "none", []db.LoyaltyStatus{baBronze})
	if b2.MatchType != "fare_only" || b2.CheckedBags != 0 {
		t.Fatalf("expected fare_only with 0 bags when override=none, got %+v", b2)
	}

	// 3. Per-booking manual override ("BA:Silver") upgrades to oneworld Sapphire
	b3 := ResolveFlightBenefits("American Airlines", "AA 2388", "Economy", "", "BA:Silver", nil)
	if b3.MatchType != "override" || b3.CheckedBags != 2 || !b3.LoungeAccess {
		t.Fatalf("expected override with 2 bags and lounge access, got %+v", b3)
	}

	// 4. Star Alliance cross-carrier match (UA Premier Gold on LH)
	uaGold := db.LoyaltyStatus{
		AirlineCode:  "UA",
		AirlineName:  "United Airlines",
		ProgramName:  "MileagePlus",
		Tier:         "Premier Gold",
		Alliance:     "star_alliance",
		AllianceTier: "star_gold",
	}
	b4 := ResolveFlightBenefits("Lufthansa", "LH 400", "Economy", "Y", "", []db.LoyaltyStatus{uaGold})
	if b4.MatchType != "alliance" || b4.CheckedBags != 2 || !b4.LoungeAccess {
		t.Fatalf("expected Star Alliance Gold benefits on LH, got %+v", b4)
	}
}

func TestGeneralMemberTier(t *testing.T) {
	// Every program offers the non-elite entry level so members without status can save it.
	programs := ListLoyaltyPrograms()
	if len(programs) == 0 {
		t.Fatal("expected loyalty programs")
	}
	for _, prog := range programs {
		if len(prog.Tiers) == 0 || prog.Tiers[0].Tier != GeneralMemberTier {
			t.Fatalf("expected %s to list %q first, got %+v", prog.AirlineCode, GeneralMemberTier, prog.Tiers)
		}
	}

	prog, tierOpt, ok := NormalizeLoyaltyProgram("ua", "general member")
	if !ok {
		t.Fatal("expected UA General Member to be a valid tier")
	}
	if prog.ProgramName != "MileagePlus" || tierOpt.AllianceTier != "" || tierOpt.Rank != 0 {
		t.Fatalf("unexpected General Member normalization: %+v %+v", prog, tierOpt)
	}

	// A saved General Member status keeps the program on file but earns no elite perks.
	uaGeneral := db.LoyaltyStatus{
		AirlineCode:  prog.AirlineCode,
		AirlineName:  prog.AirlineName,
		ProgramName:  prog.ProgramName,
		Tier:         tierOpt.Tier,
		Alliance:     prog.Alliance,
		AllianceTier: tierOpt.AllianceTier,
	}
	b := ResolveFlightBenefits("United Airlines", "UA 512", "Economy", "L", "", []db.LoyaltyStatus{uaGeneral})
	if b.MatchType != "fare_only" || b.CheckedBags != 0 || b.LoungeAccess || b.PriorityCheckIn {
		t.Fatalf("expected fare_only with no elite perks for General Member, got %+v", b)
	}
}

func TestResolveCarrierMetaAndSeatMap(t *testing.T) {
	aaMeta := ResolveCarrierMeta("flight", "American Airlines", "AA 2388", "B738")
	if aaMeta.Code != "AA" || aaMeta.LogoURL != "https://pics.avs.io/80/80/AA.png" {
		t.Fatalf("unexpected AA meta: %+v", aaMeta)
	}
	if aaMeta.ManageBookingURL != "https://www.aa.com/reservation/view/find-your-reservation" {
		t.Fatalf("unexpected AA manage booking URL: %q", aaMeta.ManageBookingURL)
	}
	if aaMeta.AeroLOPAURL != "https://www.aerolopa.com/aa-738k" {
		t.Fatalf("unexpected AA B738 AeroLOPA URL: %q", aaMeta.AeroLOPAURL)
	}

	amtrakMeta := ResolveCarrierMeta("train", "Amtrak", "Acela 2150", "")
	if amtrakMeta.ManageBookingURL == "" || amtrakMeta.LogoURL == "" {
		t.Fatalf("expected Amtrak logo & manage booking URL, got %+v", amtrakMeta)
	}

	seatMap := ResolveSeatMap("American Airlines", "AA 2388", "B738", "Boeing 737-800")
	if seatMap == nil || seatMap.Kind != "flight" || len(seatMap.Sections) != 3 || seatMap.AeroLOPAURL != "https://www.aerolopa.com/aa-738k" {
		t.Fatalf("unexpected B738 seat map: %+v", seatMap)
	}

	trainMap := ResolveVehicleSeatMap("train", "Amtrak Acela", "Acela 2153", "", "")
	if trainMap == nil || trainMap.Kind != "train" || trainMap.AircraftType != "ACELA" || len(trainMap.Sections) != 2 {
		t.Fatalf("unexpected Acela train seat map: %+v", trainMap)
	}

	eurostarMap := ResolveVehicleSeatMap("train", "Eurostar", "Eurostar 9015", "", "")
	if eurostarMap == nil || eurostarMap.Kind != "train" || eurostarMap.AircraftType != "e320" {
		t.Fatalf("unexpected Eurostar train seat map: %+v", eurostarMap)
	}

	busMap := ResolveVehicleSeatMap("bus", "FlixBus", "Route 2401", "", "")
	if busMap == nil || busMap.Kind != "bus" || len(busMap.Sections) != 1 {
		t.Fatalf("unexpected bus seat map: %+v", busMap)
	}

	if hotelMap := ResolveVehicleSeatMap("hotel", "Park Hyatt Tokyo", "Suite 3102", "", ""); hotelMap != nil {
		t.Fatalf("expected nil seat map for hotel, got %+v", hotelMap)
	}
}

func TestResolveBookingRewards(t *testing.T) {
	csr := db.PaymentCard{
		CardSlug:  "chase_sapphire_reserve",
		CardName:  "Chase Sapphire Reserve",
		Issuer:    "Chase",
		IsDefault: true,
	}
	baBenefits := &FlightBenefits{
		MatchedAirlineCode: "BA",
		MatchedTier:        "Bronze",
	}

	rewards := ResolveBookingRewards("flight", "LGA", "ORD", "Economy", "O", 420, "", []db.PaymentCard{csr}, baBenefits)
	if rewards == nil {
		t.Fatal("expected non-nil rewards")
	}
	if rewards.CardPoints != 1260 || rewards.CardCurrency != "Chase UR pts" {
		t.Fatalf("expected 1260 Chase UR pts, got %d %q", rewards.CardPoints, rewards.CardCurrency)
	}
	if rewards.AirlineMiles <= 0 || rewards.AirlineCurrency != "Avios" || rewards.TierPoints <= 0 {
		t.Fatalf("expected Avios and BA Tier Points, got %+v", rewards)
	}
}

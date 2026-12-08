package traveldata

import (
	"fmt"
	"math"
	"strings"

	"travel-app/internal/db"
)

// CreditCardSpec describes a travel credit card's earn rates, currency, and protections.
type CreditCardSpec struct {
	Slug             string   `json:"slug"`
	Name             string   `json:"name"`
	Issuer           string   `json:"issuer"`
	PointsCurrency   string   `json:"pointsCurrency"`
	FlightMultiplier float64  `json:"flightMultiplier"`
	TravelMultiplier float64  `json:"travelMultiplier"`
	CentsPerPoint    float64  `json:"centsPerPoint"`
	Protections      []string `json:"protections"`
}

// BookingRewards summarizes estimated credit card points and airline miles/tier points.
type BookingRewards struct {
	CardSlug            string   `json:"cardSlug,omitempty"`
	CardName            string   `json:"cardName,omitempty"`
	CardPoints          int      `json:"cardPoints,omitempty"`
	CardCurrency        string   `json:"cardCurrency,omitempty"`
	CardValueUSD        float64  `json:"cardValueUsd,omitempty"`
	CardProtections     []string `json:"cardProtections,omitempty"`
	LoyaltyProgram      string   `json:"loyaltyProgram,omitempty"`
	AirlineMiles        int      `json:"airlineMiles,omitempty"`
	AirlineCurrency     string   `json:"airlineCurrency,omitempty"`
	TierPoints          int      `json:"tierPoints,omitempty"`
	TierPointsLabel     string   `json:"tierPointsLabel,omitempty"`
	EstimatedDistanceMi int      `json:"estimatedDistanceMi,omitempty"`
	Note                string   `json:"note,omitempty"`
}

var creditCardCatalog = []CreditCardSpec{
	{
		Slug: "chase_sapphire_reserve", Name: "Chase Sapphire Reserve", Issuer: "Chase",
		PointsCurrency: "Chase UR pts", FlightMultiplier: 3, TravelMultiplier: 3, CentsPerPoint: 1.5,
		Protections: []string{"Trip Delay Insurance (6h+)", "Baggage Delay Insurance", "Primary Rental CDW"},
	},
	{
		Slug: "amex_platinum", Name: "American Express Platinum", Issuer: "Amex",
		PointsCurrency: "Amex MR pts", FlightMultiplier: 5, TravelMultiplier: 1, CentsPerPoint: 1.5,
		Protections: []string{"Trip Delay Insurance (6h+)", "Baggage Insurance Plan"},
	},
	{
		Slug: "chase_sapphire_preferred", Name: "Chase Sapphire Preferred", Issuer: "Chase",
		PointsCurrency: "Chase UR pts", FlightMultiplier: 2, TravelMultiplier: 2, CentsPerPoint: 1.25,
		Protections: []string{"Trip Delay Insurance (12h+)", "Baggage Delay Insurance"},
	},
	{
		Slug: "capital_one_venture_x", Name: "Capital One Venture X", Issuer: "Capital One",
		PointsCurrency: "Capital One miles", FlightMultiplier: 2, TravelMultiplier: 2, CentsPerPoint: 1.3,
		Protections: []string{"Trip Delay Coverage", "Lost Luggage Reimbursement"},
	},
	{
		Slug: "bilt_mastercard", Name: "Bilt Mastercard", Issuer: "Bilt",
		PointsCurrency: "Bilt pts", FlightMultiplier: 2, TravelMultiplier: 2, CentsPerPoint: 1.5,
		Protections: []string{"Trip Cancellation & Delay Protection"},
	},
	{
		Slug: "citi_strata_premier", Name: "Citi Strata Premier", Issuer: "Citi",
		PointsCurrency: "Citi ThankYou pts", FlightMultiplier: 3, TravelMultiplier: 3, CentsPerPoint: 1.2,
		Protections: []string{"Trip Delay Protection"},
	},
}

// ListCreditCards returns all supported travel credit cards.
func ListCreditCards() []CreditCardSpec {
	out := make([]CreditCardSpec, len(creditCardCatalog))
	copy(out, creditCardCatalog)
	return out
}

// LookupCreditCard returns the CreditCardSpec for a slug.
func LookupCreditCard(slug string) (CreditCardSpec, bool) {
	want := strings.ToLower(strings.TrimSpace(slug))
	for _, c := range creditCardCatalog {
		if c.Slug == want {
			return c, true
		}
	}
	return CreditCardSpec{}, false
}

var airportCoords = map[string][2]float64{
	"JFK": {40.6413, -73.7781}, "LGA": {40.7769, -73.8740}, "EWR": {40.6895, -74.1745},
	"ORD": {41.9742, -87.9073}, "MDW": {41.7868, -87.7522},
	"LAX": {33.9416, -118.4085}, "SFO": {37.6213, -122.3790}, "OAK": {37.7126, -122.2197}, "SJC": {37.3639, -121.9289},
	"BOS": {42.3656, -71.0096}, "MIA": {25.7959, -80.2870}, "FLL": {26.0742, -80.1506},
	"ATL": {33.6407, -84.4277}, "DFW": {32.8998, -97.0403}, "DAL": {32.8481, -96.8512},
	"DEN": {39.8561, -104.6737}, "SEA": {47.4502, -122.3088}, "LAS": {36.0840, -115.1537},
	"PHX": {33.4373, -112.0078}, "IAH": {29.9902, -95.3368}, "HOU": {29.6454, -95.2789},
	"MSP": {44.8848, -93.2223}, "DTW": {42.2162, -83.3554}, "CLT": {35.2144, -80.9473},
	"PHL": {39.8744, -75.2424}, "IAD": {38.9531, -77.4565}, "DCA": {38.8512, -77.0402},
	"BWI": {39.1774, -76.6684}, "MCO": {28.4312, -81.3081}, "SLC": {40.7899, -111.9791}, "AUS": {30.1975, -97.6664},
	"LHR": {51.4700, -0.4543}, "LGW": {51.1537, -0.1821}, "STN": {51.8860, 0.2389},
	"CDG": {49.0097, 2.5479}, "ORY": {48.7262, 2.3652}, "FRA": {50.0379, 8.5622}, "MUC": {48.3537, 11.7750},
	"AMS": {52.3105, 4.7683}, "MAD": {40.4983, -3.5676}, "BCN": {41.2974, 2.0833},
	"FCO": {41.8003, 12.2389}, "MXP": {45.6301, 8.7231}, "ZRH": {47.4582, 8.5555},
	"DUB": {53.4264, -6.2499}, "LIS": {38.7742, -9.1342}, "IST": {41.2753, 28.7519},
	"DXB": {25.2532, 55.3657}, "DOH": {25.2731, 51.6081},
	"HND": {35.5494, 139.7798}, "NRT": {35.7720, 140.3929}, "KIX": {34.4320, 135.2304},
	"ICN": {37.4602, 126.4407}, "SIN": {1.3644, 103.9915}, "HKG": {22.3080, 113.9185},
	"TPE": {25.0797, 121.2342}, "PEK": {40.0799, 116.6031}, "PVG": {31.1443, 121.8083},
	"SYD": {-33.9399, 151.1753}, "YYZ": {43.6777, -79.6248}, "YVR": {49.1967, -123.1815}, "YUL": {45.4706, -73.7408},
	"MEX": {19.4361, -99.0719}, "GRU": {-23.4356, -46.4731},
}

// GreatCircleMiles computes the approximate distance in statute miles between two IATA airports.
func GreatCircleMiles(origin, destination string) int {
	c1, ok1 := airportCoords[strings.ToUpper(strings.TrimSpace(origin))]
	c2, ok2 := airportCoords[strings.ToUpper(strings.TrimSpace(destination))]
	if !ok1 || !ok2 {
		return 0
	}
	const earthRadiusMi = 3958.8
	lat1 := c1[0] * math.Pi / 180
	lat2 := c2[0] * math.Pi / 180
	dLat := (c2[0] - c1[0]) * math.Pi / 180
	dLon := (c2[1] - c1[1]) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1)*math.Cos(lat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return int(math.Round(earthRadiusMi * c))
}

func baPartnerFarePct(bookingClass, cabinClass string) float64 {
	bc := strings.ToUpper(strings.TrimSpace(bookingClass))
	switch bc {
	case "Y", "B", "H":
		return 1.0
	case "K", "M", "L", "V":
		return 0.50
	case "S", "N", "Q", "O", "G":
		return 0.25
	case "W", "P":
		return 1.0
	case "J", "C", "D", "I", "R":
		return 1.25
	case "F", "A":
		return 1.50
	}
	switch NormalizeFareFamily(bookingClass, cabinClass) {
	case "first":
		return 1.50
	case "business":
		return 1.25
	case "premium_economy":
		return 1.0
	case "basic_economy":
		return 0.25
	default:
		return 0.50
	}
}

func baTierBonusPct(tier string) float64 {
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case "bronze":
		return 0.25
	case "silver":
		return 0.50
	case "gold":
		return 1.00
	default:
		return 0
	}
}

func spendTierBonus(tier string) float64 {
	lower := strings.ToLower(strings.TrimSpace(tier))
	switch {
	case strings.Contains(lower, "executive platinum") || strings.Contains(lower, "1k") || strings.Contains(lower, "diamond"):
		return 6
	case strings.Contains(lower, "platinum pro") || strings.Contains(lower, "platinum"):
		return 4
	case strings.Contains(lower, "gold"):
		return 3
	case strings.Contains(lower, "silver"):
		return 2
	default:
		return 0
	}
}

// ResolveBookingRewards computes estimated credit card points and airline miles/Avios + tier points.
func ResolveBookingRewards(
	bookingType, origin, destination, cabinClass, bookingClass string,
	price float64,
	paymentCardSlug string,
	userCards []db.PaymentCard,
	matchedBenefits *FlightBenefits,
) *BookingRewards {
	out := &BookingRewards{
		Note: "Estimated from total price & distance (excludes airline tax/fee split).",
	}

	// Determine card: explicit booking card > user's default saved card (unless "none")
	slug := strings.TrimSpace(paymentCardSlug)
	if slug == "" {
		for _, c := range userCards {
			if c.IsDefault {
				slug = c.CardSlug
				break
			}
		}
		if slug == "" && len(userCards) > 0 {
			slug = userCards[0].CardSlug
		}
	}

	if !strings.EqualFold(slug, "none") && slug != "" && price > 0 {
		if spec, ok := LookupCreditCard(slug); ok {
			bt := strings.ToLower(strings.TrimSpace(bookingType))
			mult := spec.TravelMultiplier
			if bt == "flight" || bt == "plane" {
				mult = spec.FlightMultiplier
			}
			pts := int(math.Round(price * mult))
			out.CardSlug = spec.Slug
			out.CardName = spec.Name
			out.CardPoints = pts
			out.CardCurrency = spec.PointsCurrency
			out.CardValueUSD = math.Round(float64(pts)*spec.CentsPerPoint) / 100
			out.CardProtections = spec.Protections
		}
	}

	bt := strings.ToLower(strings.TrimSpace(bookingType))
	if (bt == "flight" || bt == "plane") && matchedBenefits != nil && matchedBenefits.MatchedAirlineCode != "" {
		distMi := GreatCircleMiles(origin, destination)
		out.EstimatedDistanceMi = distMi
		out.LoyaltyProgram = fmt.Sprintf("%s %s", matchedBenefits.MatchedAirlineCode, matchedBenefits.MatchedTier)

		switch matchedBenefits.MatchedAirlineCode {
		case "BA":
			if distMi > 0 {
				farePct := baPartnerFarePct(bookingClass, cabinClass)
				tierBonus := baTierBonusPct(matchedBenefits.MatchedTier)
				baseAvios := math.Max(250, float64(distMi)*farePct)
				out.AirlineMiles = int(math.Round(baseAvios * (1 + tierBonus)))
				out.AirlineCurrency = "Avios"
				tp := int(math.Round(float64(distMi) * farePct * 0.025))
				if tp < 5 {
					tp = 5
				}
				out.TierPoints = tp
				out.TierPointsLabel = "BA Tier Points"
			}
		case "AA", "UA", "DL":
			if price > 0 {
				rate := 5.0 + spendTierBonus(matchedBenefits.MatchedTier)
				out.AirlineMiles = int(math.Round(price * rate))
				out.AirlineCurrency = matchedBenefits.MatchedAirlineCode + " miles"
				out.TierPoints = out.AirlineMiles
				out.TierPointsLabel = "Loyalty / Qualifying Points"
			}
		default:
			if distMi > 0 {
				out.AirlineMiles = distMi
				out.AirlineCurrency = matchedBenefits.MatchedAirlineCode + " miles"
			}
		}
	}

	if out.CardPoints == 0 && out.AirlineMiles == 0 {
		return nil
	}
	return out
}

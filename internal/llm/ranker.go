package llm

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"travel-app/internal/db"
	"travel-app/internal/traveldata"
)

// UserTravelProfile carries a user's saved loyalty statuses and travel credit cards
// into the deterministic flight ranking engine.
type UserTravelProfile struct {
	LoyaltyStatuses []db.LoyaltyStatus
	PaymentCards    []db.PaymentCard
}

type userTravelProfileContextKey struct{}

// WithUserTravelProfile attaches the user's loyalty statuses and payment cards to ctx.
func WithUserTravelProfile(ctx context.Context, profile UserTravelProfile) context.Context {
	return context.WithValue(ctx, userTravelProfileContextKey{}, profile)
}

func userTravelProfileFromContext(ctx context.Context) UserTravelProfile {
	if ctx == nil {
		return UserTravelProfile{}
	}
	if p, ok := ctx.Value(userTravelProfileContextKey{}).(UserTravelProfile); ok {
		return p
	}
	return UserTravelProfile{}
}

var durationPattern = regexp.MustCompile(`(?:(\d+)\s*h)?\s*(?:(\d+)\s*m)?`)

func parseDurationMinutes(raw string) int {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0
	}
	m := durationPattern.FindStringSubmatch(s)
	if len(m) != 3 || (m[1] == "" && m[2] == "") {
		return 0
	}
	hours, _ := strconv.Atoi(m[1])
	mins, _ := strconv.Atoi(m[2])
	return hours*60 + mins
}

func totalFlightStops(f FlightResult) int {
	if len(f.Legs) == 0 {
		return f.Stops
	}
	total := 0
	known := false
	for _, leg := range f.Legs {
		if leg.Stops >= 0 {
			total += leg.Stops
			known = true
		}
	}
	if !known {
		return f.Stops
	}
	return total
}

func totalFlightDurationMinutes(f FlightResult) int {
	if len(f.Legs) > 0 {
		total := 0
		for _, leg := range f.Legs {
			total += parseDurationMinutes(leg.Duration)
		}
		if total > 0 {
			return total
		}
	}
	return parseDurationMinutes(f.Duration)
}

// estimatedCheckedBagFeePerLeg returns standard US/international main-cabin checked bag fees
// ($35 for 1st bag, $45 for each additional bag).
func estimatedCheckedBagFeePerLeg(bags int) float64 {
	if bags <= 0 {
		return 0
	}
	if bags == 1 {
		return 35
	}
	return 35 + float64(bags-1)*45
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func appendUniqueTag(tags []string, tag string) []string {
	for _, existing := range tags {
		if strings.EqualFold(existing, tag) {
			return tags
		}
	}
	return append(tags, tag)
}

func isPreferredAirline(code string, preferred []string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" || len(preferred) == 0 {
		return false
	}
	for _, p := range preferred {
		if strings.EqualFold(strings.TrimSpace(p), code) {
			return true
		}
	}
	return false
}

// RankFlights deterministically scores and ranks candidate flights
// using base fare, requested bags, loyalty bag waivers/perks, credit card rewards,
// stops, duration, and soft budget alignment. It never mutates the caller's slice.
func RankFlights(intent *FlightSearchIntent, flights []FlightResult, profile UserTravelProfile) []FlightResult {
	if len(flights) == 0 {
		// Return an empty slice (not nil) so JSON marshals as [] instead of null.
		return []FlightResult{}
	}
	out := make([]FlightResult, len(flights))
	copy(out, flights)

	cabin := "Economy"
	passengers := 1
	checkedBags := 0
	legs := 1
	maxPrice := 0.0
	var preferredAirlines []string
	if intent != nil {
		if intent.CabinClass != "" {
			cabin = intent.CabinClass
		}
		if intent.Passengers > 0 {
			passengers = intent.Passengers
		}
		if intent.CheckedBags > 0 {
			checkedBags = intent.CheckedBags
		}
		if strings.EqualFold(intent.TripType, "roundtrip") {
			legs = 2
		}
		maxPrice = intent.MaxPrice
		preferredAirlines = intent.PreferredAirlines
	}

	// Normalize any loyalty status rows missing precomputed Alliance/AllianceTier.
	normalizedStatuses := make([]db.LoyaltyStatus, 0, len(profile.LoyaltyStatuses))
	for _, st := range profile.LoyaltyStatuses {
		if st.AllianceTier == "" && st.AirlineCode != "" && st.Tier != "" {
			if prog, tierOpt, ok := traveldata.NormalizeLoyaltyProgram(st.AirlineCode, st.Tier); ok {
				st.AirlineCode = prog.AirlineCode
				if st.ProgramName == "" {
					st.ProgramName = prog.ProgramName
				}
				st.Tier = tierOpt.Tier
				st.Alliance = prog.Alliance
				st.AllianceTier = tierOpt.AllianceTier
			}
		}
		normalizedStatuses = append(normalizedStatuses, st)
	}

	hasPriced := false
	for i := range out {
		f := &out[i]
		// Copy tags slice so we don't alias the input slice.
		if len(f.Tags) > 0 {
			tagsCopy := make([]string, len(f.Tags))
			copy(tagsCopy, f.Tags)
			f.Tags = tagsCopy
		}

		carrierHint := f.Airline
		if carrierHint == "" {
			carrierHint = f.AirlineCode
		}
		benefits := traveldata.ResolveFlightBenefits(carrierHint, f.FlightNumber, cabin, "", "", normalizedStatuses)

		if benefits.MatchType == "direct" || benefits.MatchType == "alliance" {
			tier := strings.TrimSpace(benefits.MatchedProgram + " " + benefits.MatchedTier)
			if tier == "" {
				tier = benefits.MatchedTier
			}
			f.LoyaltyTierMatched = tier
			f.LoyaltyPerks = benefits.Highlights
			f.Tags = appendUniqueTag(f.Tags, "Loyalty Match")
		}

		if f.Price <= 0 {
			// Unpriced route-directory candidate: rank by loyalty match, nonstop, duration.
			score := 1000.0
			if f.LoyaltyTierMatched != "" {
				score -= 200
			}
			if isPreferredAirline(f.AirlineCode, preferredAirlines) {
				score -= 100
			}
			if totalStops := totalFlightStops(*f); totalStops > 0 {
				score += float64(totalStops) * 50
			}
			if mins := totalFlightDurationMinutes(*f); mins > 0 {
				score += float64(mins) / 10.0
			}
			f.RankScore = round2(score)
			continue
		}

		hasPriced = true

		// 1. Deterministic checked-bag fee & loyalty waiver calculation.
		rawBagFee := estimatedCheckedBagFeePerLeg(checkedBags) * float64(legs*passengers)
		paidBags := checkedBags - benefits.CheckedBags
		if paidBags < 0 {
			paidBags = 0
		}
		netBagFee := estimatedCheckedBagFeePerLeg(paidBags) * float64(legs*passengers)
		bagSavings := rawBagFee - netBagFee
		f.EstimatedBagFee = round2(netBagFee)
		f.BagFeeSavings = round2(bagSavings)

		// 2. Deterministic best-card rewards calculation across all user saved cards.
		var bestCardValue float64
		var bestCardName string
		if len(profile.PaymentCards) > 0 {
			for _, card := range profile.PaymentCards {
				rew := traveldata.ResolveBookingRewards(
					"flight", f.Origin, f.Destination, cabin, "",
					f.Price, card.CardSlug, profile.PaymentCards, &benefits,
				)
				if rew != nil && rew.CardValueUSD > bestCardValue {
					bestCardValue = rew.CardValueUSD
					bestCardName = rew.CardName
				}
			}
		}
		f.CardRewardsValueUSD = round2(bestCardValue)
		f.RecommendedCard = bestCardName

		// 3. Effective price = base fare + net bag fees - credit card rewards value.
		effective := f.Price + netBagFee - bestCardValue
		if effective < 0 {
			effective = 0
		}
		f.EffectivePrice = round2(effective)

		// 4. Soft budget evaluation (never hides near-budget offers).
		var budgetPenalty float64
		if maxPrice > 0 {
			delta := round2(f.EffectivePrice - maxPrice)
			within := delta <= 0
			f.WithinBudget = &within
			f.BudgetDeltaUSD = delta
			if within {
				f.Tags = appendUniqueTag(f.Tags, "Under Budget")
			} else {
				f.Tags = appendUniqueTag(f.Tags, "Over Budget")
				budgetPenalty = delta * 0.5
			}
		}

		// 5. Composite deterministic rank score (lower is better).
		score := f.EffectivePrice + budgetPenalty
		if totalStops := totalFlightStops(*f); totalStops > 0 {
			score += float64(totalStops) * 45.0
		}
		if mins := totalFlightDurationMinutes(*f); mins > 0 {
			score += (float64(mins) / 60.0) * 12.0
		}
		if benefits.LoungeAccess {
			score -= 25.0
		}
		if benefits.PriorityCheckIn || benefits.PriorityBoarding != "" {
			score -= 10.0
		}
		if isPreferredAirline(f.AirlineCode, preferredAirlines) {
			score -= 15.0
		}
		f.RankScore = round2(score)
	}

	// Deterministic sort: priced offers ahead of unpriced, then lowest RankScore.
	sort.SliceStable(out, func(i, j int) bool {
		pi := out[i].Price > 0
		pj := out[j].Price > 0
		if pi != pj {
			return pi
		}
		if out[i].RankScore != out[j].RankScore {
			return out[i].RankScore < out[j].RankScore
		}
		if out[i].EffectivePrice != out[j].EffectivePrice {
			return out[i].EffectivePrice < out[j].EffectivePrice
		}
		if out[i].Stops != out[j].Stops {
			return out[i].Stops < out[j].Stops
		}
		return out[i].ID < out[j].ID
	})

	if hasPriced {
		// Assign Best Value, Cheapest, Quickest badges deterministically.
		out[0].Tags = appendUniqueTag(out[0].Tags, "Best Value")

		cheapestIdx := -1
		quickestIdx := -1
		bestMin := math.MaxInt
		for i := range out {
			if out[i].Price <= 0 {
				continue
			}
			if cheapestIdx == -1 || out[i].EffectivePrice < out[cheapestIdx].EffectivePrice {
				cheapestIdx = i
			}
			if mins := totalFlightDurationMinutes(out[i]); mins > 0 && mins < bestMin {
				bestMin = mins
				quickestIdx = i
			}
		}
		if cheapestIdx >= 0 {
			out[cheapestIdx].Tags = appendUniqueTag(out[cheapestIdx].Tags, "Cheapest")
		}
		if quickestIdx >= 0 {
			out[quickestIdx].Tags = appendUniqueTag(out[quickestIdx].Tags, "Quickest")
		}
	}

	return out
}

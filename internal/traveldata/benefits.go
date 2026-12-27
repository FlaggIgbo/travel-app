package traveldata

import (
	"fmt"
	"strings"

	"travel-app/internal/db"
)

// GeneralMemberTier is the entry-level, non-elite status offered by every program.
// It carries no alliance tier and therefore grants no elite benefits.
const GeneralMemberTier = "General Member"

// LoyaltyTierOption describes a tier within an airline's loyalty program.
type LoyaltyTierOption struct {
	Tier         string `json:"tier"`
	AllianceTier string `json:"allianceTier"`
	Rank         int    `json:"rank"`
}

// LoyaltyProgram describes an airline loyalty program and its supported tiers.
type LoyaltyProgram struct {
	AirlineCode string              `json:"airlineCode"`
	AirlineName string              `json:"airlineName"`
	ProgramName string              `json:"programName"`
	Alliance    string              `json:"alliance"` // "oneworld", "star_alliance", "skyteam", ""
	Tiers       []LoyaltyTierOption `json:"tiers"`
}

// FlightBenefits summarizes the travel perks computed for a reservation.
type FlightBenefits struct {
	MatchedAirlineCode string   `json:"matchedAirlineCode,omitempty"`
	MatchedProgram     string   `json:"matchedProgram,omitempty"`
	MatchedTier        string   `json:"matchedTier,omitempty"`
	Alliance           string   `json:"alliance,omitempty"`
	AllianceTier       string   `json:"allianceTier,omitempty"`
	MatchType          string   `json:"matchType"` // "direct", "alliance", "override", "fare_only"
	OperatingCarrier   string   `json:"operatingCarrier"`
	FareFamily         string   `json:"fareFamily"`
	CheckedBags        int      `json:"checkedBags"`
	CheckedBagsNote    string   `json:"checkedBagsNote"`
	SeatSelection      string   `json:"seatSelection"`
	PriorityCheckIn    bool     `json:"priorityCheckIn"`
	PriorityBoarding   string   `json:"priorityBoarding,omitempty"`
	LoungeAccess       bool     `json:"loungeAccess"`
	LoungeNote         string   `json:"loungeNote,omitempty"`
	Highlights         []string `json:"highlights"`
}

var loyaltyPrograms = []LoyaltyProgram{
	{
		AirlineCode: "AA", AirlineName: "American Airlines", ProgramName: "AAdvantage", Alliance: "oneworld",
		Tiers: []LoyaltyTierOption{
			{Tier: "Gold", AllianceTier: "oneworld_ruby", Rank: 1},
			{Tier: "Platinum", AllianceTier: "oneworld_sapphire", Rank: 2},
			{Tier: "Platinum Pro", AllianceTier: "oneworld_emerald", Rank: 3},
			{Tier: "Executive Platinum", AllianceTier: "oneworld_emerald", Rank: 4},
		},
	},
	{
		AirlineCode: "BA", AirlineName: "British Airways", ProgramName: "The British Airways Club", Alliance: "oneworld",
		Tiers: []LoyaltyTierOption{
			{Tier: "Bronze", AllianceTier: "oneworld_ruby", Rank: 1},
			{Tier: "Silver", AllianceTier: "oneworld_sapphire", Rank: 2},
			{Tier: "Gold", AllianceTier: "oneworld_emerald", Rank: 3},
		},
	},
	{
		AirlineCode: "AS", AirlineName: "Alaska Airlines", ProgramName: "Mileage Plan", Alliance: "oneworld",
		Tiers: []LoyaltyTierOption{
			{Tier: "MVP", AllianceTier: "oneworld_ruby", Rank: 1},
			{Tier: "MVP Gold", AllianceTier: "oneworld_sapphire", Rank: 2},
			{Tier: "MVP Gold 75K", AllianceTier: "oneworld_emerald", Rank: 3},
		},
	},
	{
		AirlineCode: "IB", AirlineName: "Iberia", ProgramName: "Iberia Plus", Alliance: "oneworld",
		Tiers: []LoyaltyTierOption{
			{Tier: "Plata", AllianceTier: "oneworld_ruby", Rank: 1},
			{Tier: "Oro", AllianceTier: "oneworld_sapphire", Rank: 2},
			{Tier: "Platino", AllianceTier: "oneworld_emerald", Rank: 3},
		},
	},
	{
		AirlineCode: "JL", AirlineName: "Japan Airlines", ProgramName: "JAL Mileage Bank", Alliance: "oneworld",
		Tiers: []LoyaltyTierOption{
			{Tier: "Crystal", AllianceTier: "oneworld_ruby", Rank: 1},
			{Tier: "Sapphire", AllianceTier: "oneworld_sapphire", Rank: 2},
			{Tier: "Diamond", AllianceTier: "oneworld_emerald", Rank: 3},
		},
	},
	{
		AirlineCode: "QR", AirlineName: "Qatar Airways", ProgramName: "Privilege Club", Alliance: "oneworld",
		Tiers: []LoyaltyTierOption{
			{Tier: "Silver", AllianceTier: "oneworld_ruby", Rank: 1},
			{Tier: "Gold", AllianceTier: "oneworld_sapphire", Rank: 2},
			{Tier: "Platinum", AllianceTier: "oneworld_emerald", Rank: 3},
		},
	},
	{
		AirlineCode: "UA", AirlineName: "United Airlines", ProgramName: "MileagePlus", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "Premier Silver", AllianceTier: "star_silver", Rank: 1},
			{Tier: "Premier Gold", AllianceTier: "star_gold", Rank: 2},
			{Tier: "Premier Platinum", AllianceTier: "star_gold", Rank: 3},
			{Tier: "Premier 1K", AllianceTier: "star_gold", Rank: 4},
		},
	},
	{
		AirlineCode: "LH", AirlineName: "Lufthansa", ProgramName: "Miles & More", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "Frequent Traveller", AllianceTier: "star_silver", Rank: 1},
			{Tier: "Senator", AllianceTier: "star_gold", Rank: 2},
			{Tier: "HON Circle", AllianceTier: "star_gold", Rank: 3},
		},
	},
	{
		AirlineCode: "AC", AirlineName: "Air Canada", ProgramName: "Aeroplan", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "25K", AllianceTier: "star_silver", Rank: 1},
			{Tier: "35K", AllianceTier: "star_silver", Rank: 2},
			{Tier: "50K", AllianceTier: "star_gold", Rank: 3},
			{Tier: "75K", AllianceTier: "star_gold", Rank: 4},
			{Tier: "Super Elite", AllianceTier: "star_gold", Rank: 5},
		},
	},
	{
		AirlineCode: "NH", AirlineName: "All Nippon Airways", ProgramName: "ANA Mileage Club", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "Bronze", AllianceTier: "star_silver", Rank: 1},
			{Tier: "Platinum", AllianceTier: "star_gold", Rank: 2},
			{Tier: "Diamond", AllianceTier: "star_gold", Rank: 3},
		},
	},
	{
		AirlineCode: "SQ", AirlineName: "Singapore Airlines", ProgramName: "KrisFlyer", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "Elite Silver", AllianceTier: "star_silver", Rank: 1},
			{Tier: "Elite Gold", AllianceTier: "star_gold", Rank: 2},
			{Tier: "PPS Club", AllianceTier: "star_gold", Rank: 3},
		},
	},
	{
		AirlineCode: "TK", AirlineName: "Turkish Airlines", ProgramName: "Miles&Smiles", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "Classic Plus", AllianceTier: "star_silver", Rank: 1},
			{Tier: "Elite", AllianceTier: "star_gold", Rank: 2},
			{Tier: "Elite Plus", AllianceTier: "star_gold", Rank: 3},
		},
	},
	{
		AirlineCode: "LX", AirlineName: "SWISS", ProgramName: "Miles & More", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "Frequent Traveller", AllianceTier: "star_silver", Rank: 1},
			{Tier: "Senator", AllianceTier: "star_gold", Rank: 2},
			{Tier: "HON Circle", AllianceTier: "star_gold", Rank: 3},
		},
	},
	{
		AirlineCode: "TP", AirlineName: "TAP Air Portugal", ProgramName: "Miles&Go", Alliance: "star_alliance",
		Tiers: []LoyaltyTierOption{
			{Tier: "Silver", AllianceTier: "star_silver", Rank: 1},
			{Tier: "Gold", AllianceTier: "star_gold", Rank: 2},
		},
	},
	{
		AirlineCode: "DL", AirlineName: "Delta Air Lines", ProgramName: "SkyMiles", Alliance: "skyteam",
		Tiers: []LoyaltyTierOption{
			{Tier: "Silver Medallion", AllianceTier: "skyteam_elite", Rank: 1},
			{Tier: "Gold Medallion", AllianceTier: "skyteam_elite_plus", Rank: 2},
			{Tier: "Platinum Medallion", AllianceTier: "skyteam_elite_plus", Rank: 3},
			{Tier: "Diamond Medallion", AllianceTier: "skyteam_elite_plus", Rank: 4},
		},
	},
	{
		AirlineCode: "AF", AirlineName: "Air France", ProgramName: "Flying Blue", Alliance: "skyteam",
		Tiers: []LoyaltyTierOption{
			{Tier: "Silver", AllianceTier: "skyteam_elite", Rank: 1},
			{Tier: "Gold", AllianceTier: "skyteam_elite_plus", Rank: 2},
			{Tier: "Platinum", AllianceTier: "skyteam_elite_plus", Rank: 3},
		},
	},
	{
		AirlineCode: "KL", AirlineName: "KLM Royal Dutch Airlines", ProgramName: "Flying Blue", Alliance: "skyteam",
		Tiers: []LoyaltyTierOption{
			{Tier: "Silver", AllianceTier: "skyteam_elite", Rank: 1},
			{Tier: "Gold", AllianceTier: "skyteam_elite_plus", Rank: 2},
			{Tier: "Platinum", AllianceTier: "skyteam_elite_plus", Rank: 3},
		},
	},
	{
		AirlineCode: "VS", AirlineName: "Virgin Atlantic", ProgramName: "Flying Club", Alliance: "skyteam",
		Tiers: []LoyaltyTierOption{
			{Tier: "Silver", AllianceTier: "skyteam_elite", Rank: 1},
			{Tier: "Gold", AllianceTier: "skyteam_elite_plus", Rank: 2},
		},
	},
}

// ListLoyaltyPrograms returns all supported airline loyalty programs and their tiers.
func ListLoyaltyPrograms() []LoyaltyProgram {
	out := make([]LoyaltyProgram, len(loyaltyPrograms))
	copy(out, loyaltyPrograms)
	// Every program also offers its non-elite entry level ("General Member"), which is
	// not part of the elite tier data above but is selectable so members without status
	// can still save their program + membership number.
	for i := range out {
		tiers := make([]LoyaltyTierOption, 0, len(out[i].Tiers)+1)
		tiers = append(tiers, generalMemberOption)
		out[i].Tiers = append(tiers, out[i].Tiers...)
	}
	return out
}

// generalMemberOption is the non-elite entry-level tier shared by every program.
var generalMemberOption = LoyaltyTierOption{Tier: GeneralMemberTier, AllianceTier: "", Rank: 0}

// NormalizeLoyaltyProgram resolves an airline code + tier into canonical program metadata.
func NormalizeLoyaltyProgram(airlineCode, tier string) (LoyaltyProgram, LoyaltyTierOption, bool) {
	code := strings.ToUpper(strings.TrimSpace(airlineCode))
	wantTier := strings.TrimSpace(tier)
	for _, prog := range loyaltyPrograms {
		if prog.AirlineCode != code {
			continue
		}
		if strings.EqualFold(GeneralMemberTier, wantTier) {
			return prog, generalMemberOption, true
		}
		for _, t := range prog.Tiers {
			if strings.EqualFold(t.Tier, wantTier) {
				return prog, t, true
			}
		}
		return prog, LoyaltyTierOption{}, false
	}
	return LoyaltyProgram{}, LoyaltyTierOption{}, false
}

// ResolveCarrierCode extracts an IATA airline code from a vehicle number (e.g. "AA 2388")
// or carrier name (e.g. "American Airlines").
func ResolveCarrierCode(carrier, vehicleNumber string) string {
	if m := flightCodeRegex.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(vehicleNumber))); len(m) >= 2 && m[1] != "" {
		if _, ok := airlines[m[1]]; ok {
			return m[1]
		}
	}
	upper := strings.ToUpper(strings.TrimSpace(carrier))
	if _, ok := airlines[upper]; ok {
		return upper
	}
	lower := strings.ToLower(strings.TrimSpace(carrier))
	if lower != "" {
		for code, ap := range airlines {
			if strings.Contains(strings.ToLower(ap.Name), lower) || strings.Contains(lower, strings.ToLower(ap.Name)) {
				return code
			}
		}
		for _, prog := range loyaltyPrograms {
			if strings.Contains(lower, strings.ToLower(prog.AirlineName)) {
				return prog.AirlineCode
			}
		}
	}
	return upper
}

func allianceForCarrier(code string) string {
	for _, prog := range loyaltyPrograms {
		if prog.AirlineCode == code {
			return prog.Alliance
		}
	}
	return ""
}

func allianceTierRank(allianceTier string) int {
	switch allianceTier {
	case "oneworld_ruby", "star_silver", "skyteam_elite":
		return 1
	case "oneworld_sapphire", "star_gold", "skyteam_elite_plus":
		return 2
	case "oneworld_emerald":
		return 3
	default:
		return 0
	}
}

func formatAllianceLabel(alliance, allianceTier string) string {
	switch allianceTier {
	case "oneworld_ruby":
		return "oneworld Ruby"
	case "oneworld_sapphire":
		return "oneworld Sapphire"
	case "oneworld_emerald":
		return "oneworld Emerald"
	case "star_silver":
		return "Star Alliance Silver"
	case "star_gold":
		return "Star Alliance Gold"
	case "skyteam_elite":
		return "SkyTeam Elite"
	case "skyteam_elite_plus":
		return "SkyTeam Elite Plus"
	default:
		return alliance
	}
}

// NormalizeFareFamily maps a booking class (RBD letter or fare label) and cabin class
// into a normalized fare family: basic_economy, main_cabin, premium_economy, business, or first.
func NormalizeFareFamily(bookingClass, cabinClass string) string {
	bc := strings.ToUpper(strings.TrimSpace(bookingClass))
	cc := strings.ToLower(strings.TrimSpace(cabinClass))

	switch {
	case strings.Contains(bc, "BASIC") || bc == "BE" || bc == "E":
		return "basic_economy"
	case strings.Contains(bc, "MAIN") || strings.Contains(bc, "STANDARD") || strings.Contains(bc, "FLEX"):
		return "main_cabin"
	case strings.Contains(bc, "PREMIUM") || bc == "W" || bc == "P":
		return "premium_economy"
	case strings.Contains(bc, "BUSINESS") || bc == "J" || bc == "C" || bc == "D" || bc == "I" || bc == "R":
		return "business"
	case strings.Contains(bc, "FIRST") || bc == "F" || bc == "A":
		return "first"
	case bc == "Y" || bc == "B" || bc == "H" || bc == "K" || bc == "M" || bc == "L" || bc == "V" || bc == "S" || bc == "N" || bc == "Q" || bc == "O" || bc == "G":
		return "main_cabin"
	}

	switch {
	case strings.Contains(cc, "first"):
		return "first"
	case strings.Contains(cc, "business"):
		return "business"
	case strings.Contains(cc, "premium"):
		return "premium_economy"
	case strings.Contains(cc, "basic"):
		return "basic_economy"
	default:
		return "main_cabin"
	}
}

func parseLoyaltyOverride(raw string) (airlineCode, tier string, disabled bool, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", false, false
	}
	if strings.EqualFold(trimmed, "none") {
		return "", "", true, true
	}
	if strings.Contains(trimmed, ":") {
		parts := strings.SplitN(trimmed, ":", 2)
		return strings.ToUpper(strings.TrimSpace(parts[0])), strings.TrimSpace(parts[1]), false, true
	}
	parts := strings.Fields(trimmed)
	if len(parts) >= 2 {
		return strings.ToUpper(parts[0]), strings.Join(parts[1:], " "), false, true
	}
	return "", "", false, false
}

// ResolveFlightBenefits computes baggage, seat selection, boarding, and lounge perks
// from the operating carrier, booking/cabin class, per-booking override, and saved user loyalty statuses.
func ResolveFlightBenefits(carrier, vehicleNumber, cabinClass, bookingClass, loyaltyOverride string, userStatuses []db.LoyaltyStatus) FlightBenefits {
	opCode := ResolveCarrierCode(carrier, vehicleNumber)
	opAlliance := allianceForCarrier(opCode)
	fareFamily := NormalizeFareFamily(bookingClass, cabinClass)

	benefits := FlightBenefits{
		OperatingCarrier: opCode,
		FareFamily:       fareFamily,
		MatchType:        "fare_only",
	}

	// Base fare-class benefits before elite status
	switch fareFamily {
	case "first":
		benefits.CheckedBags = 2
		benefits.CheckedBagsNote = "2 free checked bags (First Class)"
		benefits.SeatSelection = "Free First Class seat selection at booking"
		benefits.PriorityCheckIn = true
		benefits.PriorityBoarding = "Group 1"
		benefits.LoungeAccess = true
		benefits.LoungeNote = "First Class lounge access"
	case "business":
		benefits.CheckedBags = 2
		benefits.CheckedBagsNote = "2 free checked bags (Business Class)"
		benefits.SeatSelection = "Free Business Class seat selection at booking"
		benefits.PriorityCheckIn = true
		benefits.PriorityBoarding = "Group 1–2"
		benefits.LoungeAccess = true
		benefits.LoungeNote = "Business Class lounge access"
	case "premium_economy":
		benefits.CheckedBags = 2
		benefits.CheckedBagsNote = "2 free checked bags (Premium Economy)"
		benefits.SeatSelection = "Free Premium Economy seat selection at booking"
		benefits.PriorityCheckIn = true
		benefits.PriorityBoarding = "Group 4"
	case "basic_economy":
		benefits.CheckedBags = 0
		benefits.CheckedBagsNote = "No free checked bags (Basic Economy)"
		benefits.SeatSelection = "Assigned at check-in (paid advance selection)"
	default: // main_cabin
		benefits.CheckedBags = 0
		benefits.CheckedBagsNote = "Standard fare rules apply"
		benefits.SeatSelection = "Standard seat selection at booking"
	}

	// Determine matched status (override takes precedence over saved profile statuses)
	var matched *db.LoyaltyStatus
	if ovCode, ovTier, disabled, hasOverride := parseLoyaltyOverride(loyaltyOverride); hasOverride {
		if !disabled {
			if prog, tierOpt, valid := NormalizeLoyaltyProgram(ovCode, ovTier); valid {
				matched = &db.LoyaltyStatus{
					AirlineCode:  prog.AirlineCode,
					AirlineName:  prog.AirlineName,
					ProgramName:  prog.ProgramName,
					Tier:         tierOpt.Tier,
					Alliance:     prog.Alliance,
					AllianceTier: tierOpt.AllianceTier,
				}
				benefits.MatchType = "override"
			}
		}
	} else {
		bestScore := -1
		for i := range userStatuses {
			st := userStatuses[i]
			score := -1
			matchType := ""
			// A non-elite "General Member" status carries no alliance tier and earns no
			// reciprocal perks, so it is not treated as a loyalty match.
			rank := allianceTierRank(st.AllianceTier)
			if rank > 0 && strings.EqualFold(st.AirlineCode, opCode) {
				score = 100 + rank
				matchType = "direct"
			} else if rank > 0 && opAlliance != "" && st.Alliance == opAlliance {
				score = rank
				matchType = "alliance"
			}
			if score > bestScore {
				bestScore = score
				cp := st
				matched = &cp
				benefits.MatchType = matchType
			}
		}
	}

	if matched != nil {
		benefits.MatchedAirlineCode = matched.AirlineCode
		benefits.MatchedProgram = matched.ProgramName
		if benefits.MatchedProgram == "" {
			benefits.MatchedProgram = matched.AirlineName
		}
		benefits.MatchedTier = matched.Tier
		benefits.Alliance = matched.Alliance
		benefits.AllianceTier = matched.AllianceTier

		tierRank := allianceTierRank(matched.AllianceTier)
		allianceLabel := formatAllianceLabel(matched.Alliance, matched.AllianceTier)

		// Apply status perks by tier rank & alliance
		if tierRank >= 1 { // oneworld Ruby / Star Silver / SkyTeam Elite
			if benefits.CheckedBags < 1 {
				benefits.CheckedBags = 1
				benefits.CheckedBagsNote = fmt.Sprintf("1 free checked bag (%s %s / %s)", matched.AirlineCode, matched.Tier, allianceLabel)
			}
			if fareFamily == "basic_economy" || fareFamily == "main_cabin" {
				if opCode == "AA" && matched.AirlineCode != "AA" {
					benefits.SeatSelection = "Free Main Cabin / preferred seat selection up to 24h before departure"
				} else {
					benefits.SeatSelection = "Free standard seat selection at booking; preferred seats 24h before"
				}
			}
			benefits.PriorityCheckIn = true
			if benefits.PriorityBoarding == "" {
				benefits.PriorityBoarding = "Group 4 (Priority)"
			}
		}
		if tierRank >= 2 { // oneworld Sapphire / Star Gold / SkyTeam Elite+
			if benefits.CheckedBags < 2 {
				benefits.CheckedBags = 2
				benefits.CheckedBagsNote = fmt.Sprintf("2 free checked bags (%s %s / %s)", matched.AirlineCode, matched.Tier, allianceLabel)
			}
			if fareFamily == "basic_economy" || fareFamily == "main_cabin" {
				benefits.SeatSelection = "Free preferred & extra-legroom seat selection at booking"
			}
			benefits.PriorityBoarding = "Group 2–3 (Priority)"
			benefits.LoungeAccess = true
			benefits.LoungeNote = fmt.Sprintf("Business / %s lounge access", allianceLabel)
		}
		if tierRank >= 3 { // oneworld Emerald
			if benefits.CheckedBags < 3 {
				benefits.CheckedBags = 3
				benefits.CheckedBagsNote = fmt.Sprintf("3 free checked bags (%s %s / %s)", matched.AirlineCode, matched.Tier, allianceLabel)
			}
			benefits.PriorityBoarding = "Group 1–2 (First/Priority)"
			benefits.LoungeAccess = true
			benefits.LoungeNote = fmt.Sprintf("First Class / %s lounge access", allianceLabel)
		}
	}

	// Build concise UI highlights
	highlights := make([]string, 0, 5)
	if benefits.CheckedBags > 0 {
		bagWord := "bags"
		if benefits.CheckedBags == 1 {
			bagWord = "bag"
		}
		highlights = append(highlights, fmt.Sprintf("%d free checked %s", benefits.CheckedBags, bagWord))
	} else {
		highlights = append(highlights, "No free checked bags")
	}
	if benefits.SeatSelection != "" {
		highlights = append(highlights, benefits.SeatSelection)
	}
	if benefits.PriorityCheckIn {
		highlights = append(highlights, "Priority check-in")
	}
	if benefits.PriorityBoarding != "" {
		highlights = append(highlights, benefits.PriorityBoarding+" boarding")
	}
	if benefits.LoungeAccess && benefits.LoungeNote != "" {
		highlights = append(highlights, benefits.LoungeNote)
	}
	benefits.Highlights = highlights

	return benefits
}

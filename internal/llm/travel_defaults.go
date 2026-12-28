package llm

import (
	"regexp"
	"strings"

	"travel-app/internal/traveldata"
)

// Fields reported in FlightSearchIntent.DefaultedFields when the advisor supplied
// a value the traveler never stated.
const (
	DefaultedFieldCabinClass  = "cabinClass"
	DefaultedFieldCarryOnBags = "carryOnBags"
	DefaultedFieldCheckedBags = "checkedBags"
)

var (
	// noBagsRE matches prompts that rule out baggage entirely ("no bags", "no luggage").
	noBagsRE = regexp.MustCompile(`(?i)\b(no|zero|without)\s+(bags?|luggage|suitcases?)\b`)
	// noCheckedBagsRE matches prompts that rule out checked bags while allowing a
	// carry-on ("no checked bags", "carry-on only", "just a carry-on").
	noCheckedBagsRE = regexp.MustCompile(`(?i)\bno\s+(checked|hold)\s+(bags?|luggage|suitcases?)\b|\b(carry[\s-]?on|hand\s+luggage)\s+(only|and\s+nothing\s+else)\b|\b(only|just)\s+(a\s+|one\s+)?(carry[\s-]?on|hand\s+luggage)\b`)
	// noCarryOnRE matches prompts that rule out a carry-on ("no carry-on", "checked bags only").
	noCarryOnRE = regexp.MustCompile(`(?i)\bno\s+carry[\s-]?on\b|\bchecked\s+(bags?\s+)?only\b`)
)

// promptBagOverrides returns the explicit zero-bag overrides stated in a free-form
// prompt. Prompts reach us as integers (0 == "unspecified"), so this cue match is
// what keeps a stated "carry-on only" from being upgraded to the international
// one-suitcase default.
func promptBagOverrides(prompt string) (carryOn, checked *int) {
	if strings.TrimSpace(prompt) == "" {
		return nil, nil
	}
	zero := 0
	if noBagsRE.MatchString(prompt) {
		return &zero, &zero
	}
	if noCheckedBagsRE.MatchString(prompt) {
		checked = &zero
	}
	if noCarryOnRE.MatchString(prompt) {
		carryOn = &zero
	}
	return carryOn, checked
}

// ApplyTravelDefaults fills in the advisor's traveler defaults - Economy class, one
// carry-on plus no checked bag on domestic routes, and one carry-on plus one checked
// suitcase internationally - for every criterion the traveler did not state, and
// records those assumptions on the intent.
//
// Overrides win field by field: a positive bag count already on the intent (parsed
// from a prompt or supplied structurally) is preserved, and an explicit zero in
// overrides is honoured instead of being defaulted away.
func ApplyTravelDefaults(intent *FlightSearchIntent, overrides traveldata.TripPreferenceOverrides) traveldata.TripCriteria {
	if intent == nil {
		return traveldata.TripCriteria{}
	}

	resolved := overrides

	if resolved.CarryOnBags == nil && intent.CarryOnBags > 0 {
		carryOn := intent.CarryOnBags
		resolved.CarryOnBags = &carryOn
	}
	if resolved.CheckedBags == nil && intent.CheckedBags > 0 {
		checked := intent.CheckedBags
		resolved.CheckedBags = &checked
	}
	if cabin := strings.TrimSpace(intent.CabinClass); cabin != "" &&
		(resolved.CabinClass == nil || strings.TrimSpace(*resolved.CabinClass) == "") {
		resolved.CabinClass = &cabin
	}

	criteria := traveldata.ResolveTripCriteria(intent.Origin, intent.Destination, resolved)

	intent.CabinClass = criteria.CabinClass
	intent.CarryOnBags = criteria.CarryOnBags
	intent.CheckedBags = criteria.CheckedBags
	intent.RouteScope = string(criteria.Scope)
	intent.DefaultedFields = criteria.DefaultedFields
	return criteria
}

// resolveTravelDefaults builds the traveler's explicit overrides for one request and
// applies the defaults. A nil bag pointer means the client omitted the field (default
// applies); a pointer to 0 is a deliberate "no bags" decision and is left alone.
func resolveTravelDefaults(intent *FlightSearchIntent, req LLMSearchRequest) traveldata.TripCriteria {
	overrides := traveldata.TripPreferenceOverrides{
		CarryOnBags: req.CarryOnBags,
		CheckedBags: req.CheckedBags,
	}

	// Cues in the prompt are explicit zeros too, even though they arrive as 0.
	promptCarryOn, promptChecked := promptBagOverrides(req.Prompt)
	if overrides.CarryOnBags == nil {
		overrides.CarryOnBags = promptCarryOn
	}
	if overrides.CheckedBags == nil {
		overrides.CheckedBags = promptChecked
	}

	return ApplyTravelDefaults(intent, overrides)
}

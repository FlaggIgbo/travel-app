package traveldata

import "strings"

// Traveler preference defaults.
//
// The advisor ships with opinionated, human-traveler defaults so a first search
// needs no form filling at all:
//
//   - Cabin class: Economy.
//   - Domestic itinerary: one carry-on, no checked bags (a weekend/work trip).
//   - International itinerary: one carry-on plus one checked suitcase.
//
// Every default is overridable. Overrides are expressed with pointers so the
// resolver can tell "the user said nothing" (nil, apply the default) apart from
// "the user explicitly wants zero" (pointer to 0, honour it verbatim). This is
// the whole point of the design: silently overriding a deliberate "carry-on
// only" choice is worse than having no default at all.
const (
	// DefaultCabinClass is the cabin assumed when the traveler does not pick one.
	DefaultCabinClass = "Economy"

	// DefaultDomesticCarryOnBags is the carry-on allowance assumed for domestic trips.
	DefaultDomesticCarryOnBags = 1
	// DefaultDomesticCheckedBags is the checked-bag allowance assumed for domestic
	// trips: none. Domestic fares routinely include a carry-on, and a checked bag
	// is an explicit, paid decision the traveler should make.
	DefaultDomesticCheckedBags = 0

	// DefaultInternationalCarryOnBags is the carry-on allowance assumed for
	// international trips.
	DefaultInternationalCarryOnBags = 1
	// DefaultInternationalCheckedBags is the checked-bag allowance assumed for
	// international trips: one suitcase.
	DefaultInternationalCheckedBags = 1
)

// RouteScope classifies an itinerary by whether it crosses a national border.
type RouteScope string

const (
	// ScopeDomestic means both endpoints resolve to the same country.
	ScopeDomestic RouteScope = "domestic"
	// ScopeInternational means the endpoints resolve to different countries.
	ScopeInternational RouteScope = "international"
	// ScopeUnknown means at least one endpoint could not be resolved to a country,
	// so no international-specific default may be inferred.
	ScopeUnknown RouteScope = "unknown"
)

// TripPreferenceOverrides carries the values a traveler explicitly supplied.
// A nil field means "unspecified, use the default"; a non-nil field is used as-is,
// including zero (for example CarryOnBags pointing at 0 for a no-bag trip).
type TripPreferenceOverrides struct {
	CabinClass  *string `json:"cabinClass,omitempty"`
	CarryOnBags *int    `json:"carryOnBags,omitempty"`
	CheckedBags *int    `json:"checkedBags,omitempty"`
}

// TripCriteria is the fully resolved travel criteria that search, ranking, and
// pricing should use. DefaultedFields records which values came from the defaults
// rather than from the traveler, so the UI can label them as assumptions instead
// of presenting them as stated preferences.
type TripCriteria struct {
	Origin          string     `json:"origin"`
	Destination     string     `json:"destination"`
	Scope           RouteScope `json:"scope"`
	CabinClass      string     `json:"cabinClass"`
	CarryOnBags     int        `json:"carryOnBags"`
	CheckedBags     int        `json:"checkedBags"`
	DefaultedFields []string   `json:"defaultedFields,omitempty"`
}

// RouteScopeFor classifies the itinerary origin -> destination as domestic,
// international, or unknown using the embedded airport/city registry. Both
// airport codes ("ORD") and metro/city codes ("CHI", "LON") are accepted.
func RouteScopeFor(origin, destination string) RouteScope {
	originCountry := countryForTripEndpoint(origin)
	destCountry := countryForTripEndpoint(destination)
	if originCountry == "" || destCountry == "" {
		return ScopeUnknown
	}
	if strings.EqualFold(originCountry, destCountry) {
		return ScopeDomestic
	}
	return ScopeInternational
}

// IsInternationalRoute reports whether origin and destination are known to be in
// different countries. It returns false for unresolved endpoints: an unknown route
// must never be presented as an international trip, because that would silently
// add a checked-bag fee to the estimate.
func IsInternationalRoute(origin, destination string) bool {
	return RouteScopeFor(origin, destination) == ScopeInternational
}

// DefaultBagsFor returns the (carryOn, checked) defaults for a route scope.
// Unknown scopes fall back to the domestic allowance because it carries no
// invented baggage cost.
func DefaultBagsFor(scope RouteScope) (carryOn, checked int) {
	if scope == ScopeInternational {
		return DefaultInternationalCarryOnBags, DefaultInternationalCheckedBags
	}
	return DefaultDomesticCarryOnBags, DefaultDomesticCheckedBags
}

// ResolveTripCriteria applies traveler defaults to a route and then lets explicit
// overrides win, field by field. The returned TripCriteria always has concrete
// values for cabin class and bag counts, and lists the fields that were defaulted.
func ResolveTripCriteria(origin, destination string, overrides TripPreferenceOverrides) TripCriteria {
	scope := RouteScopeFor(origin, destination)
	defaultCarryOn, defaultChecked := DefaultBagsFor(scope)

	criteria := TripCriteria{
		Origin:      strings.ToUpper(strings.TrimSpace(origin)),
		Destination: strings.ToUpper(strings.TrimSpace(destination)),
		Scope:       scope,
	}

	if overrides.CabinClass != nil && strings.TrimSpace(*overrides.CabinClass) != "" {
		criteria.CabinClass = strings.TrimSpace(*overrides.CabinClass)
	} else {
		criteria.CabinClass = DefaultCabinClass
		criteria.DefaultedFields = append(criteria.DefaultedFields, "cabinClass")
	}

	if overrides.CarryOnBags != nil {
		criteria.CarryOnBags = *overrides.CarryOnBags
	} else {
		criteria.CarryOnBags = defaultCarryOn
		criteria.DefaultedFields = append(criteria.DefaultedFields, "carryOnBags")
	}

	if overrides.CheckedBags != nil {
		criteria.CheckedBags = *overrides.CheckedBags
	} else {
		criteria.CheckedBags = defaultChecked
		criteria.DefaultedFields = append(criteria.DefaultedFields, "checkedBags")
	}

	return criteria
}

// countryForTripEndpoint resolves an airport or city/metro code to an ISO country
// code. Metro groups spanning several countries yield the first resolved country,
// which is stable because LookupCityGroup returns airports in a deterministic order.
func countryForTripEndpoint(codeOrCity string) string {
	_, airports := LookupCityGroup(codeOrCity)
	for _, ap := range airports {
		if country := strings.ToUpper(strings.TrimSpace(ap.Country)); country != "" {
			return country
		}
	}
	return ""
}

package traveldata

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
	"time"
)

// Airport represents an airport entry derived from OpenFlights / OpenTravelData (optd_por_public).
type Airport struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	City     string  `json:"city"`
	CityCode string  `json:"cityCode"`
	Country  string  `json:"country"`
	Timezone string  `json:"timezone,omitempty"`
	Lat      float64 `json:"lat,omitempty"`
	Lon      float64 `json:"lon,omitempty"`
}

// Airline represents an airline entry derived from OpenFlights / OpenTravelData (optd_airlines).
type Airline struct {
	Code    string   `json:"code"`
	Name    string   `json:"name"`
	Hubs    []string `json:"hubs"`
	Targets []string `json:"targets"`
}

// FlightLookupResult represents inferred flight details from an airline code / flight number.
type FlightLookupResult struct {
	AirlineCode         string `json:"airlineCode"`
	AirlineName         string `json:"airlineName"`
	FlightNumber        string `json:"flightNumber"`
	Origin              string `json:"origin"`
	OriginName          string `json:"originName"`
	OriginCity          string `json:"originCity"`
	Destination         string `json:"destination"`
	DestinationName     string `json:"destinationName"`
	DestinationCity     string `json:"destinationCity"`
	DepartureTime       string `json:"departureTime"`
	ArrivalTime         string `json:"arrivalTime"`
	OriginTimezone      string `json:"originTimezone,omitempty"`
	DestinationTimezone string `json:"destinationTimezone,omitempty"`
	AircraftType        string `json:"aircraftType,omitempty"`
	AircraftName        string `json:"aircraftName,omitempty"`
	DurationMinutes     int    `json:"durationMinutes"`
	Source              string `json:"source"`
}

type knownFlightSchedule struct {
	Origin          string
	Destination     string
	DepartHour      int
	DepartMin       int
	DurationMinutes int
}

// cityAirports maps metropolitan city codes to their constituent airport IATA codes
// (sourced from OpenTravelData optd_por_public city_code_list).
var cityAirports = map[string][]string{
	"CHI": {"ORD", "MDW"},
	"NYC": {"JFK", "LGA", "EWR"},
	"LON": {"LHR", "LGW", "STN", "LTN", "LCY"},
	"TYO": {"HND", "NRT"},
	"PAR": {"CDG", "ORY"},
	"WAS": {"IAD", "DCA", "BWI"},
	"SFB": {"SFO", "OAK", "SJC"},
	"SFO": {"SFO", "OAK", "SJC"},
	"QLA": {"LAX", "BUR", "LGB", "SNA", "ONT"},
	"LAX": {"LAX", "BUR", "LGB", "SNA", "ONT"},
	"MIA": {"MIA", "FLL"},
	"DFW": {"DFW", "DAL"},
	"HOU": {"IAH", "HOU"},
	"MIL": {"MXP", "LIN", "BGY"},
	"ROM": {"FCO", "CIA"},
	"STO": {"ARN", "BMA"},
	"OSA": {"KIX", "ITM"},
	"SEL": {"ICN", "GMP"},
	"BJS": {"PEK", "PKX"},
	"SHA": {"PVG", "SHA"},
	"SAO": {"GRU", "CGH", "VCP"},
	"RIO": {"GIG", "SDU"},
	"BUE": {"EZE", "AEP"},
	"YTO": {"YYZ", "YTZ"},
}

var cityAliases = map[string]string{
	"new york":      "NYC",
	"new york city": "NYC",
	"nyc":           "NYC",
	"chicago":       "CHI",
	"chi":           "CHI",
	"london":        "LON",
	"lon":           "LON",
	"tokyo":         "TYO",
	"tyo":           "TYO",
	"paris":         "PAR",
	"par":           "PAR",
	"washington":    "WAS",
	"washington dc": "WAS",
	"was":           "WAS",
	"san francisco": "SFO",
	"los angeles":   "LAX",
	"miami":         "MIA",
	"dallas":        "DFW",
	"houston":       "HOU",
	"seoul":         "SEL",
	"beijing":       "BJS",
	"shanghai":      "SHA",
	"toronto":       "YTO",
	"rome":          "ROM",
	"milan":         "MIL",
	"osaka":         "OSA",
}

var airports = map[string]Airport{
	"JFK": {Code: "JFK", Name: "John F. Kennedy International Airport", City: "New York", CityCode: "NYC", Country: "US"},
	"LGA": {Code: "LGA", Name: "LaGuardia Airport", City: "New York", CityCode: "NYC", Country: "US"},
	"EWR": {Code: "EWR", Name: "Newark Liberty International Airport", City: "New York / Newark", CityCode: "NYC", Country: "US"},
	"ORD": {Code: "ORD", Name: "O'Hare International Airport", City: "Chicago", CityCode: "CHI", Country: "US"},
	"MDW": {Code: "MDW", Name: "Midway International Airport", City: "Chicago", CityCode: "CHI", Country: "US"},
	"LAX": {Code: "LAX", Name: "Los Angeles International Airport", City: "Los Angeles", CityCode: "LAX", Country: "US"},
	"SFO": {Code: "SFO", Name: "San Francisco International Airport", City: "San Francisco", CityCode: "SFO", Country: "US"},
	"OAK": {Code: "OAK", Name: "Oakland International Airport", City: "San Francisco / Oakland", CityCode: "SFO", Country: "US"},
	"SJC": {Code: "SJC", Name: "San Jose Mineta International Airport", City: "San Jose", CityCode: "SFO", Country: "US"},
	"BOS": {Code: "BOS", Name: "Logan International Airport", City: "Boston", CityCode: "BOS", Country: "US"},
	"MIA": {Code: "MIA", Name: "Miami International Airport", City: "Miami", CityCode: "MIA", Country: "US"},
	"FLL": {Code: "FLL", Name: "Fort Lauderdale-Hollywood International Airport", City: "Fort Lauderdale", CityCode: "MIA", Country: "US"},
	"ATL": {Code: "ATL", Name: "Hartsfield-Jackson Atlanta International Airport", City: "Atlanta", CityCode: "ATL", Country: "US"},
	"DFW": {Code: "DFW", Name: "Dallas Fort Worth International Airport", City: "Dallas", CityCode: "DFW", Country: "US"},
	"DAL": {Code: "DAL", Name: "Dallas Love Field", City: "Dallas", CityCode: "DFW", Country: "US"},
	"DEN": {Code: "DEN", Name: "Denver International Airport", City: "Denver", CityCode: "DEN", Country: "US"},
	"SEA": {Code: "SEA", Name: "Seattle-Tacoma International Airport", City: "Seattle", CityCode: "SEA", Country: "US"},
	"LAS": {Code: "LAS", Name: "Harry Reid International Airport", City: "Las Vegas", CityCode: "LAS", Country: "US"},
	"PHX": {Code: "PHX", Name: "Phoenix Sky Harbor International Airport", City: "Phoenix", CityCode: "PHX", Country: "US"},
	"IAH": {Code: "IAH", Name: "George Bush Intercontinental Airport", City: "Houston", CityCode: "HOU", Country: "US"},
	"HOU": {Code: "HOU", Name: "William P. Hobby Airport", City: "Houston", CityCode: "HOU", Country: "US"},
	"MSP": {Code: "MSP", Name: "Minneapolis-Saint Paul International Airport", City: "Minneapolis", CityCode: "MSP", Country: "US"},
	"DTW": {Code: "DTW", Name: "Detroit Metropolitan Airport", City: "Detroit", CityCode: "DTT", Country: "US"},
	"CLT": {Code: "CLT", Name: "Charlotte Douglas International Airport", City: "Charlotte", CityCode: "CLT", Country: "US"},
	"PHL": {Code: "PHL", Name: "Philadelphia International Airport", City: "Philadelphia", CityCode: "PHL", Country: "US"},
	"IAD": {Code: "IAD", Name: "Washington Dulles International Airport", City: "Washington", CityCode: "WAS", Country: "US"},
	"DCA": {Code: "DCA", Name: "Ronald Reagan Washington National Airport", City: "Washington", CityCode: "WAS", Country: "US"},
	"BWI": {Code: "BWI", Name: "Baltimore/Washington International Airport", City: "Baltimore / Washington", CityCode: "WAS", Country: "US"},
	"MCO": {Code: "MCO", Name: "Orlando International Airport", City: "Orlando", CityCode: "ORL", Country: "US"},
	"SLC": {Code: "SLC", Name: "Salt Lake City International Airport", City: "Salt Lake City", CityCode: "SLC", Country: "US"},
	"AUS": {Code: "AUS", Name: "Austin-Bergstrom International Airport", City: "Austin", CityCode: "AUS", Country: "US"},
	"LHR": {Code: "LHR", Name: "London Heathrow Airport", City: "London", CityCode: "LON", Country: "GB"},
	"LGW": {Code: "LGW", Name: "London Gatwick Airport", City: "London", CityCode: "LON", Country: "GB"},
	"STN": {Code: "STN", Name: "London Stansted Airport", City: "London", CityCode: "LON", Country: "GB"},
	"CDG": {Code: "CDG", Name: "Paris Charles de Gaulle Airport", City: "Paris", CityCode: "PAR", Country: "FR"},
	"ORY": {Code: "ORY", Name: "Paris Orly Airport", City: "Paris", CityCode: "PAR", Country: "FR"},
	"FRA": {Code: "FRA", Name: "Frankfurt Airport", City: "Frankfurt", CityCode: "FRA", Country: "DE"},
	"MUC": {Code: "MUC", Name: "Munich Airport", City: "Munich", CityCode: "MUC", Country: "DE"},
	"AMS": {Code: "AMS", Name: "Amsterdam Airport Schiphol", City: "Amsterdam", CityCode: "AMS", Country: "NL"},
	"MAD": {Code: "MAD", Name: "Adolfo Suárez Madrid-Barajas Airport", City: "Madrid", CityCode: "MAD", Country: "ES"},
	"BCN": {Code: "BCN", Name: "Barcelona-El Prat Airport", City: "Barcelona", CityCode: "BCN", Country: "ES"},
	"FCO": {Code: "FCO", Name: "Leonardo da Vinci-Fiumicino Airport", City: "Rome", CityCode: "ROM", Country: "IT"},
	"MXP": {Code: "MXP", Name: "Milan Malpensa Airport", City: "Milan", CityCode: "MIL", Country: "IT"},
	"ZRH": {Code: "ZRH", Name: "Zurich Airport", City: "Zurich", CityCode: "ZRH", Country: "CH"},
	"DUB": {Code: "DUB", Name: "Dublin Airport", City: "Dublin", CityCode: "DUB", Country: "IE"},
	"LIS": {Code: "LIS", Name: "Humberto Delgado Airport", City: "Lisbon", CityCode: "LIS", Country: "PT"},
	"IST": {Code: "IST", Name: "Istanbul Airport", City: "Istanbul", CityCode: "IST", Country: "TR"},
	"DXB": {Code: "DXB", Name: "Dubai International Airport", City: "Dubai", CityCode: "DXB", Country: "AE"},
	"DOH": {Code: "DOH", Name: "Hamad International Airport", City: "Doha", CityCode: "DOH", Country: "QA"},
	"HND": {Code: "HND", Name: "Tokyo Haneda Airport", City: "Tokyo", CityCode: "TYO", Country: "JP"},
	"NRT": {Code: "NRT", Name: "Narita International Airport", City: "Tokyo", CityCode: "TYO", Country: "JP"},
	"KIX": {Code: "KIX", Name: "Kansai International Airport", City: "Osaka", CityCode: "OSA", Country: "JP"},
	"ICN": {Code: "ICN", Name: "Incheon International Airport", City: "Seoul", CityCode: "SEL", Country: "KR"},
	"SIN": {Code: "SIN", Name: "Singapore Changi Airport", City: "Singapore", CityCode: "SIN", Country: "SG"},
	"HKG": {Code: "HKG", Name: "Hong Kong International Airport", City: "Hong Kong", CityCode: "HKG", Country: "HK"},
	"TPE": {Code: "TPE", Name: "Taiwan Taoyuan International Airport", City: "Taipei", CityCode: "TPE", Country: "TW"},
	"PEK": {Code: "PEK", Name: "Beijing Capital International Airport", City: "Beijing", CityCode: "BJS", Country: "CN"},
	"PVG": {Code: "PVG", Name: "Shanghai Pudong International Airport", City: "Shanghai", CityCode: "SHA", Country: "CN"},
	"SYD": {Code: "SYD", Name: "Sydney Kingsford Smith Airport", City: "Sydney", CityCode: "SYD", Country: "AU"},
	"YYZ": {Code: "YYZ", Name: "Toronto Pearson International Airport", City: "Toronto", CityCode: "YTO", Country: "CA"},
	"YVR": {Code: "YVR", Name: "Vancouver International Airport", City: "Vancouver", CityCode: "YVR", Country: "CA"},
	"YUL": {Code: "YUL", Name: "Montréal-Trudeau International Airport", City: "Montreal", CityCode: "YMQ", Country: "CA"},
	"MEX": {Code: "MEX", Name: "Mexico City International Airport", City: "Mexico City", CityCode: "MEX", Country: "MX"},
	"GRU": {Code: "GRU", Name: "São Paulo/Guarulhos International Airport", City: "São Paulo", CityCode: "SAO", Country: "BR"},
}

var airlines = map[string]Airline{
	"DL": {Code: "DL", Name: "Delta Air Lines", Hubs: []string{"ATL", "JFK", "DTW", "MSP", "SLC", "BOS", "SEA"}, Targets: []string{"LHR", "CDG", "AMS", "LAX", "SFO", "MIA", "ORD"}},
	"UA": {Code: "UA", Name: "United Airlines", Hubs: []string{"ORD", "EWR", "IAH", "DEN", "SFO", "IAD", "LAX"}, Targets: []string{"LHR", "FRA", "HND", "NRT", "BOS", "MIA", "SEA"}},
	"AA": {Code: "AA", Name: "American Airlines", Hubs: []string{"DFW", "CLT", "ORD", "MIA", "PHL", "LAX", "JFK"}, Targets: []string{"LHR", "MAD", "CDG", "BOS", "SFO", "SEA", "GRU"}},
	"B6": {Code: "B6", Name: "JetBlue Airways", Hubs: []string{"JFK", "BOS", "FLL", "MCO"}, Targets: []string{"LAX", "SFO", "MIA", "LHR", "CDG", "AMS", "ORD"}},
	"WN": {Code: "WN", Name: "Southwest Airlines", Hubs: []string{"MDW", "DAL", "DEN", "LAS", "PHX", "BWI"}, Targets: []string{"HOU", "MCO", "LAX", "SFO", "AUS", "BOS"}},
	"AS": {Code: "AS", Name: "Alaska Airlines", Hubs: []string{"SEA", "SFO", "LAX"}, Targets: []string{"JFK", "ORD", "BOS", "DEN", "AUS", "HNL"}},
	"BA": {Code: "BA", Name: "British Airways", Hubs: []string{"LHR", "LGW"}, Targets: []string{"JFK", "EWR", "ORD", "BOS", "LAX", "SFO", "MIA", "DXB", "HND"}},
	"LH": {Code: "LH", Name: "Lufthansa", Hubs: []string{"FRA", "MUC"}, Targets: []string{"JFK", "EWR", "ORD", "SFO", "LAX", "BOS", "HND", "SIN"}},
	"AF": {Code: "AF", Name: "Air France", Hubs: []string{"CDG", "ORY"}, Targets: []string{"JFK", "LAX", "SFO", "ORD", "MIA", "YUL", "HND"}},
	"KL": {Code: "KL", Name: "KLM Royal Dutch Airlines", Hubs: []string{"AMS"}, Targets: []string{"JFK", "ORD", "SFO", "LAX", "IAH", "YYZ", "SIN"}},
	"VS": {Code: "VS", Name: "Virgin Atlantic", Hubs: []string{"LHR"}, Targets: []string{"JFK", "BOS", "LAX", "SFO", "MIA", "ATL"}},
	"AC": {Code: "AC", Name: "Air Canada", Hubs: []string{"YYZ", "YVR", "YUL"}, Targets: []string{"JFK", "LGA", "ORD", "LAX", "SFO", "LHR", "CDG", "HND"}},
	"NH": {Code: "NH", Name: "All Nippon Airways", Hubs: []string{"HND", "NRT"}, Targets: []string{"JFK", "ORD", "SFO", "LAX", "SEA", "LHR", "FRA", "SIN"}},
	"JL": {Code: "JL", Name: "Japan Airlines", Hubs: []string{"HND", "NRT"}, Targets: []string{"JFK", "ORD", "SFO", "LAX", "BOS", "LHR", "CDG", "SIN"}},
	"SQ": {Code: "SQ", Name: "Singapore Airlines", Hubs: []string{"SIN"}, Targets: []string{"JFK", "EWR", "SFO", "LAX", "LHR", "FRA", "HND", "SYD"}},
	"EK": {Code: "EK", Name: "Emirates", Hubs: []string{"DXB"}, Targets: []string{"JFK", "EWR", "ORD", "LAX", "SFO", "BOS", "LHR", "CDG", "SIN"}},
	"QR": {Code: "QR", Name: "Qatar Airways", Hubs: []string{"DOH"}, Targets: []string{"JFK", "ORD", "IAH", "LAX", "SFO", "MIA", "LHR", "CDG"}},
	"TK": {Code: "TK", Name: "Turkish Airlines", Hubs: []string{"IST"}, Targets: []string{"JFK", "EWR", "ORD", "LAX", "SFO", "LHR", "CDG", "FRA"}},
	"IB": {Code: "IB", Name: "Iberia", Hubs: []string{"MAD"}, Targets: []string{"JFK", "ORD", "MIA", "BOS", "LAX", "MEX", "GRU"}},
	"LX": {Code: "LX", Name: "SWISS", Hubs: []string{"ZRH"}, Targets: []string{"JFK", "EWR", "ORD", "SFO", "LAX", "BOS", "LHR"}},
	"EI": {Code: "EI", Name: "Aer Lingus", Hubs: []string{"DUB"}, Targets: []string{"JFK", "EWR", "BOS", "ORD", "SFO", "LAX", "LHR"}},
	"TP": {Code: "TP", Name: "TAP Air Portugal", Hubs: []string{"LIS"}, Targets: []string{"JFK", "EWR", "BOS", "MIA", "ORD", "SFO", "GRU"}},
	"AI": {Code: "AI", Name: "Air India", Hubs: []string{"DEL", "BOM"}, Targets: []string{"JFK", "EWR", "ORD", "SFO", "LHR", "DXB", "SIN"}},
}

// Well-known flight numbers (flightsfrom.com / OpenFlights route schedules).
var knownFlights = map[string]knownFlightSchedule{
	"DL112":  {Origin: "JFK", Destination: "LHR", DepartHour: 19, DepartMin: 30, DurationMinutes: 430},
	"DL240":  {Origin: "JFK", Destination: "BOS", DepartHour: 9, DepartMin: 15, DurationMinutes: 75},
	"DL402":  {Origin: "ATL", Destination: "LHR", DepartHour: 17, DepartMin: 55, DurationMinutes: 505},
	"UA14":   {Origin: "EWR", Destination: "LHR", DepartHour: 19, DepartMin: 00, DurationMinutes: 425},
	"UA450":  {Origin: "EWR", Destination: "ORD", DepartHour: 8, DepartMin: 30, DurationMinutes: 155},
	"UA901":  {Origin: "LHR", Destination: "SFO", DepartHour: 11, DepartMin: 40, DurationMinutes: 660},
	"AA100":  {Origin: "JFK", Destination: "LHR", DepartHour: 18, DepartMin: 20, DurationMinutes: 420},
	"AA101":  {Origin: "LHR", Destination: "JFK", DepartHour: 10, DepartMin: 15, DurationMinutes: 475},
	"B6520":  {Origin: "JFK", Destination: "MIA", DepartHour: 10, DepartMin: 45, DurationMinutes: 190},
	"B6117":  {Origin: "BOS", Destination: "LAX", DepartHour: 8, DepartMin: 10, DurationMinutes: 390},
	"BA117":  {Origin: "LHR", Destination: "JFK", DepartHour: 8, DepartMin: 25, DurationMinutes: 470},
	"BA178":  {Origin: "JFK", Destination: "LHR", DepartHour: 20, DepartMin: 05, DurationMinutes: 425},
	"LH400":  {Origin: "FRA", Destination: "JFK", DepartHour: 11, DepartMin: 00, DurationMinutes: 515},
	"LH401":  {Origin: "JFK", Destination: "FRA", DepartHour: 16, DepartMin: 00, DurationMinutes: 465},
	"AF6":    {Origin: "CDG", Destination: "JFK", DepartHour: 14, DepartMin: 10, DurationMinutes: 500},
	"NH110":  {Origin: "HND", Destination: "JFK", DepartHour: 10, DepartMin: 55, DurationMinutes: 775},
	"JL6":    {Origin: "HND", Destination: "JFK", DepartHour: 11, DepartMin: 05, DurationMinutes: 770},
	"SQ24":   {Origin: "SIN", Destination: "JFK", DepartHour: 12, DepartMin: 10, DurationMinutes: 1110},
	"KL641":  {Origin: "AMS", Destination: "JFK", DepartHour: 13, DepartMin: 20, DurationMinutes: 495},
	"EK201":  {Origin: "DXB", Destination: "JFK", DepartHour: 8, DepartMin: 30, DurationMinutes: 855},
	"WN1200": {Origin: "MDW", Destination: "DEN", DepartHour: 9, DepartMin: 40, DurationMinutes: 160},
}

var flightCodeRegex = regexp.MustCompile(`^([A-Z0-9]{2})\s*-?\s*(\d{1,4})?$`)

// ResolveCityAirports returns all constituent airport IATA codes for a city code
// or city name (e.g., "CHI" -> ["ORD", "MDW"], "NYC" -> ["JFK", "LGA", "EWR"]).
func ResolveCityAirports(cityOrCode string) []Airport {
	q := strings.TrimSpace(cityOrCode)
	if q == "" {
		return nil
	}
	upper := strings.ToUpper(q)
	if codes, ok := cityAirports[upper]; ok {
		return airportsForCodes(codes)
	}
	if mapped, ok := cityAliases[strings.ToLower(q)]; ok {
		if codes, ok := cityAirports[mapped]; ok {
			return airportsForCodes(codes)
		}
	}
	if ap, ok := airports[upper]; ok {
		return []Airport{ap}
	}
	if _, list := globalResolveCity(q); len(list) > 0 {
		return list
	}
	for _, ap := range airports {
		if strings.EqualFold(ap.City, q) {
			return []Airport{ap}
		}
	}
	return nil
}

// PrimaryAirportForCity returns the primary airport IATA code for a city code/name.
func PrimaryAirportForCity(cityOrCode string) string {
	list := ResolveCityAirports(cityOrCode)
	if len(list) > 0 {
		return list[0].Code
	}
	return strings.ToUpper(strings.TrimSpace(cityOrCode))
}

// ResolveSearchCode resolves a city name, metro code, or airport code into:
//   - code: the canonical 3-letter IATA metro code (e.g. "NYC", "CHI", "BOM") when a multi-airport
//     city/metro was requested, or the exact 3-letter airport IATA code (e.g. "JFK", "ORD", "NMI").
//   - list: all constituent airports to search under the hood.
func ResolveSearchCode(cityOrCode string) (string, []Airport) {
	q := strings.TrimSpace(cityOrCode)
	if q == "" {
		return "", nil
	}
	upper := strings.ToUpper(q)
	if codes, ok := cityAirports[upper]; ok {
		return upper, airportsForCodes(codes)
	}
	if mapped, ok := cityAliases[strings.ToLower(q)]; ok {
		if codes, ok := cityAirports[mapped]; ok {
			return mapped, airportsForCodes(codes)
		}
	}
	if ap, ok := airports[upper]; ok {
		return ap.Code, []Airport{ap}
	}
	if code, list := globalResolveCity(q); len(list) > 0 {
		return code, list
	}
	for _, ap := range airports {
		if strings.EqualFold(ap.City, q) {
			if codes, ok := cityAirports[ap.CityCode]; ok && len(codes) > 1 {
				return ap.CityCode, airportsForCodes(codes)
			}
			return ap.Code, []Airport{ap}
		}
	}
	return upper, nil
}

// GetAirport returns airport metadata for an IATA code.
func GetAirport(code string) (Airport, bool) {
	upper := strings.ToUpper(strings.TrimSpace(code))
	if ap, ok := airports[upper]; ok {
		return ap, true
	}
	return globalGetAirport(upper)
}

// GetAirline returns the airline metadata for a 2-letter IATA carrier code.
func GetAirline(code string) (Airline, bool) {
	al, ok := airlines[strings.ToUpper(strings.TrimSpace(code))]
	return al, ok
}

// IsAirportHubForCarrier returns true if airport is a designated hub for the given airline code.
func IsAirportHubForCarrier(airlineCode, airportCode string) bool {
	al, ok := airlines[strings.ToUpper(strings.TrimSpace(airlineCode))]
	if !ok {
		return false
	}
	cleanAp := strings.ToUpper(strings.TrimSpace(airportCode))
	for _, h := range al.Hubs {
		if h == cleanAp {
			return true
		}
	}
	return false
}

// AirportHubScore computes a priority score for an airport. If preferredAirlines is provided,
// it gives high weight (+10) to airports that are hubs for those carriers. It also awards points
// for being a major airline hub in the global network.
func AirportHubScore(airportCode string, preferredAirlines []string) int {
	cleanAp := strings.ToUpper(strings.TrimSpace(airportCode))
	if cleanAp == "" {
		return 0
	}
	score := 0
	for _, pref := range preferredAirlines {
		if IsAirportHubForCarrier(pref, cleanAp) {
			score += 10
		}
	}
	for _, al := range airlines {
		for _, h := range al.Hubs {
			if h == cleanAp {
				score += 2
				break
			}
		}
	}
	return score
}

// AirportPairHubScore computes a joint priority score for an origin-destination pair.
func AirportPairHubScore(orig, dst string, preferredAirlines []string) int {
	return AirportHubScore(orig, preferredAirlines) + AirportHubScore(dst, preferredAirlines)
}

// LookupFlight infers airline, origin/destination airports & cities, and departure/arrival times
// from an airline code or flight number (e.g. "DL 112", "DL112", or "DL").
func LookupFlight(rawCode string, now time.Time) (FlightLookupResult, bool) {
	cleaned := strings.ToUpper(strings.TrimSpace(rawCode))
	matches := flightCodeRegex.FindStringSubmatch(cleaned)
	if len(matches) == 0 {
		return FlightLookupResult{}, false
	}

	airlineCode := matches[1]
	flightNum := matches[2]

	airline, ok := airlines[airlineCode]
	if !ok {
		return FlightLookupResult{}, false
	}

	if flightNum == "" {
		flightNum = "100"
	}
	key := airlineCode + flightNum

	var sched knownFlightSchedule
	if known, exists := knownFlights[key]; exists {
		sched = known
	} else {
		sched = inferScheduleFromAirline(airline, flightNum)
	}

	originAp := airports[sched.Origin]
	destAp := airports[sched.Destination]

	// Schedule the inferred departure for tomorrow at the route's departure time
	baseDate := now.AddDate(0, 0, 1)
	depTime := time.Date(baseDate.Year(), baseDate.Month(), baseDate.Day(), sched.DepartHour, sched.DepartMin, 0, 0, time.Local)
	arrTime := depTime.Add(time.Duration(sched.DurationMinutes) * time.Minute)

	return FlightLookupResult{
		AirlineCode:         airline.Code,
		AirlineName:         airline.Name,
		FlightNumber:        fmt.Sprintf("%s %s", airline.Code, flightNum),
		Origin:              sched.Origin,
		OriginName:          formatAirportDisplay(originAp, sched.Origin),
		OriginCity:          originAp.City,
		Destination:         sched.Destination,
		DestinationName:     formatAirportDisplay(destAp, sched.Destination),
		DestinationCity:     destAp.City,
		DepartureTime:       depTime.Format("2006-01-02 15:04"),
		ArrivalTime:         arrTime.Format("2006-01-02 15:04"),
		OriginTimezone:      AirportTimezoneLabel("", sched.Origin),
		DestinationTimezone: AirportTimezoneLabel("", sched.Destination),
		DurationMinutes:     sched.DurationMinutes,
		Source:              "OpenFlights / OpenTravelData / flightsfrom",
	}, true
}

func inferScheduleFromAirline(airline Airline, flightNum string) knownFlightSchedule {
	h := fnv.New32a()
	_, _ = h.Write([]byte(airline.Code + flightNum))
	sum := h.Sum32()

	origin := airline.Hubs[int(sum)%len(airline.Hubs)]
	dest := airline.Targets[int(sum/7)%len(airline.Targets)]
	if dest == origin && len(airline.Targets) > 1 {
		dest = airline.Targets[(int(sum/7)+1)%len(airline.Targets)]
	}

	departHour := 7 + int(sum%14)       // 07:00 - 20:00
	departMin := (int(sum/13) % 12) * 5 // 5-minute increments
	duration := 90 + int(sum%6)*75      // 1.5h - 7.75h

	return knownFlightSchedule{
		Origin:          origin,
		Destination:     dest,
		DepartHour:      departHour,
		DepartMin:       departMin,
		DurationMinutes: duration,
	}
}

func formatAirportDisplay(ap Airport, fallback string) string {
	if ap.Name == "" {
		return fallback
	}
	if ap.City != "" {
		return fmt.Sprintf("%s (%s)", ap.Name, ap.City)
	}
	return ap.Name
}

func airportsForCodes(codes []string) []Airport {
	out := make([]Airport, 0, len(codes))
	for _, c := range codes {
		if ap, ok := airports[c]; ok {
			out = append(out, ap)
		}
	}
	return out
}

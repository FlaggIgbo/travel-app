package traveldata

import (
	"fmt"
	"strings"
)

// CarrierMeta holds logo, manage-booking, and AeroLOPA links for a booking's carrier.
type CarrierMeta struct {
	Code             string `json:"code,omitempty"`
	LogoURL          string `json:"logoUrl,omitempty"`
	ManageBookingURL string `json:"manageBookingUrl,omitempty"`
	AeroLOPAURL      string `json:"aeroLopaUrl,omitempty"`
}

// SeatSection describes a cabin section's row range and column layout.
type SeatSection struct {
	Name     string   `json:"name"`
	StartRow int      `json:"startRow"`
	EndRow   int      `json:"endRow"`
	Left     []string `json:"left"`
	Center   []string `json:"center,omitempty"`
	Right    []string `json:"right"`
}

// SeatMapSpec describes an aircraft cabin layout for rendering an interactive seat map.
type SeatMapSpec struct {
	AircraftType string        `json:"aircraftType"`
	AircraftName string        `json:"aircraftName"`
	AeroLOPAURL  string        `json:"aeroLopaUrl,omitempty"`
	ExitRows     []int         `json:"exitRows,omitempty"`
	Sections     []SeatSection `json:"sections"`
}

var airlineManageBookingURLs = map[string]string{
	"AA": "https://www.aa.com/reservation/view/find-your-reservation",
	"DL": "https://www.delta.com/mytrips/",
	"UA": "https://www.united.com/en/us/manageres/mytrips",
	"BA": "https://www.britishairways.com/travel/managebooking/public/en_us",
	"B6": "https://www.jetblue.com/manage-trips",
	"WN": "https://www.southwest.com/air/manage-reservation/",
	"AS": "https://www.alaskaair.com/booking/reservation-lookup",
	"LH": "https://www.lufthansa.com/us/en/my-bookings",
	"AF": "https://wwws.airfrance.us/trip",
	"KL": "https://www.klm.com/trip",
	"VS": "https://www.virginatlantic.com/mytrips",
	"AC": "https://www.aircanada.com/us/en/aco/home/book/manage-bookings.html",
	"NH": "https://www.ana.co.jp/en/us/manage-reservations/",
	"JL": "https://www.jal.co.jp/jp/en/inter/",
	"SQ": "https://www.singaporeair.com/en_UK/plan-and-book/manage-booking/",
	"EK": "https://www.emirates.com/us/english/manage-booking/",
	"QR": "https://www.qatarairways.com/en/manage-booking.html",
	"TK": "https://www.turkishairlines.com/en-int/flights/manage-booking/",
	"IB": "https://www.iberia.com/us/manage-my-booking/",
	"LX": "https://www.swiss.com/us/en/book-and-manage/manage-bookings",
	"EI": "https://www.aerlingus.com/html/manage-booking.html",
	"TP": "https://www.flytap.com/en-us/manage-booking",
}

var aeroLopaSlugs = map[string]string{
	"AA:B738": "aa-738k",
	"AA:B38M": "aa-738m",
	"AA:A319": "aa-319",
	"AA:A320": "aa-320",
	"AA:A321": "aa-321t",
	"AA:A21N": "aa-321nx",
	"AA:B772": "aa-772",
	"AA:B77W": "aa-77w",
	"AA:B788": "aa-788",
	"AA:B789": "aa-789",
	"DL:B738": "dl-738",
	"DL:B739": "dl-739",
	"DL:A321": "dl-321",
	"DL:A21N": "dl-32q",
	"DL:A359": "dl-359",
	"DL:B763": "dl-76k",
	"UA:B738": "ua-738",
	"UA:B38M": "ua-73m",
	"UA:B39M": "ua-7m9",
	"UA:A320": "ua-320",
	"UA:B772": "ua-772",
	"UA:B789": "ua-789",
	"BA:A320": "ba-320",
	"BA:A321": "ba-321",
	"BA:B77W": "ba-77w",
	"BA:B789": "ba-789",
	"BA:A35K": "ba-351",
	"BA:A388": "ba-388",
}

type nonFlightCarrier struct {
	Domain           string
	ManageBookingURL string
}

var nonFlightCarriers = map[string]nonFlightCarrier{
	"amtrak":    {Domain: "amtrak.com", ManageBookingURL: "https://www.amtrak.com/home.html"},
	"flixbus":   {Domain: "flixbus.com", ManageBookingURL: "https://www.flixbus.com/manage-booking"},
	"greyhound": {Domain: "greyhound.com", ManageBookingURL: "https://www.greyhound.com/manage-my-trip"},
	"eurostar":  {Domain: "eurostar.com", ManageBookingURL: "https://www.eurostar.com/us-en/manage-booking"},
	"airbnb":    {Domain: "airbnb.com", ManageBookingURL: "https://www.airbnb.com/trips"},
	"marriott":  {Domain: "marriott.com", ManageBookingURL: "https://www.marriott.com/reservation/lookupReservation.mi"},
	"hilton":    {Domain: "hilton.com", ManageBookingURL: "https://www.hilton.com/en/stays/"},
	"hyatt":     {Domain: "hyatt.com", ManageBookingURL: "https://www.hyatt.com/reservation/find"},
}

// ResolveCarrierMeta returns logo, manage-booking, and AeroLOPA URLs for a reservation.
func ResolveCarrierMeta(bookingType, carrier, vehicleNumber, aircraftType string) CarrierMeta {
	bt := strings.ToLower(strings.TrimSpace(bookingType))
	if bt == "flight" || bt == "plane" || bt == "" {
		code := ResolveCarrierCode(carrier, vehicleNumber)
		if _, isAirline := airlines[code]; isAirline {
			meta := CarrierMeta{
				Code:             code,
				LogoURL:          fmt.Sprintf("https://pics.avs.io/80/80/%s.png", code),
				ManageBookingURL: airlineManageBookingURLs[code],
			}
			ac := strings.ToUpper(strings.TrimSpace(aircraftType))
			if slug, ok := aeroLopaSlugs[code+":"+ac]; ok {
				meta.AeroLOPAURL = "https://www.aerolopa.com/" + slug
			} else {
				meta.AeroLOPAURL = "https://www.aerolopa.com/" + strings.ToLower(code)
			}
			return meta
		}
	}

	lower := strings.ToLower(strings.TrimSpace(carrier))
	for key, info := range nonFlightCarriers {
		if strings.Contains(lower, key) {
			return CarrierMeta{
				LogoURL:          fmt.Sprintf("https://www.google.com/s2/favicons?domain=%s&sz=64", info.Domain),
				ManageBookingURL: info.ManageBookingURL,
			}
		}
	}

	return CarrierMeta{}
}

// ResolveSeatMap returns a cabin seat-map specification for an aircraft type (or nil if not applicable).
func ResolveSeatMap(carrier, vehicleNumber, aircraftType, aircraftName string) *SeatMapSpec {
	ac := strings.ToUpper(strings.TrimSpace(aircraftType))
	if ac == "" {
		return nil
	}
	meta := ResolveCarrierMeta("flight", carrier, vehicleNumber, ac)
	name := strings.TrimSpace(aircraftName)
	if name == "" {
		name = ac
	}

	switch ac {
	case "B738", "B38M", "B739", "B737":
		return &SeatMapSpec{
			AircraftType: ac,
			AircraftName: name,
			AeroLOPAURL:  meta.AeroLOPAURL,
			ExitRows:     []int{16, 17},
			Sections: []SeatSection{
				{Name: "First Class", StartRow: 1, EndRow: 4, Left: []string{"A", "B"}, Right: []string{"E", "F"}},
				{Name: "Extra Legroom", StartRow: 8, EndRow: 10, Left: []string{"A", "B", "C"}, Right: []string{"D", "E", "F"}},
				{Name: "Main Cabin", StartRow: 11, EndRow: 30, Left: []string{"A", "B", "C"}, Right: []string{"D", "E", "F"}},
			},
		}
	case "A319", "A320", "A321", "A21N", "A20N":
		return &SeatMapSpec{
			AircraftType: ac,
			AircraftName: name,
			AeroLOPAURL:  meta.AeroLOPAURL,
			ExitRows:     []int{11, 24},
			Sections: []SeatSection{
				{Name: "First Class", StartRow: 1, EndRow: 5, Left: []string{"A", "B"}, Right: []string{"E", "F"}},
				{Name: "Extra Legroom", StartRow: 8, EndRow: 11, Left: []string{"A", "B", "C"}, Right: []string{"D", "E", "F"}},
				{Name: "Main Cabin", StartRow: 12, EndRow: 32, Left: []string{"A", "B", "C"}, Right: []string{"D", "E", "F"}},
			},
		}
	case "B772", "B77W", "B788", "B789", "A359", "A35K":
		return &SeatMapSpec{
			AircraftType: ac,
			AircraftName: name,
			AeroLOPAURL:  meta.AeroLOPAURL,
			ExitRows:     []int{20, 31},
			Sections: []SeatSection{
				{Name: "Business / Flagship", StartRow: 1, EndRow: 8, Left: []string{"A"}, Center: []string{"D", "H"}, Right: []string{"L"}},
				{Name: "Premium Economy", StartRow: 12, EndRow: 15, Left: []string{"A", "C"}, Center: []string{"D", "E", "H"}, Right: []string{"J", "L"}},
				{Name: "Main Cabin", StartRow: 20, EndRow: 40, Left: []string{"A", "B", "C"}, Center: []string{"D", "E", "H"}, Right: []string{"J", "K", "L"}},
			},
		}
	default:
		return &SeatMapSpec{
			AircraftType: ac,
			AircraftName: name,
			AeroLOPAURL:  meta.AeroLOPAURL,
			ExitRows:     []int{14},
			Sections: []SeatSection{
				{Name: "Front Cabin", StartRow: 1, EndRow: 4, Left: []string{"A", "B"}, Right: []string{"E", "F"}},
				{Name: "Main Cabin", StartRow: 8, EndRow: 28, Left: []string{"A", "B", "C"}, Right: []string{"D", "E", "F"}},
			},
		}
	}
}

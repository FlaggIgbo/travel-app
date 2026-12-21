package trips

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"travel-app/internal/db"
	"travel-app/internal/traveldata"
)

const (
	SameHubTightThreshold       = 45 * time.Minute
	CrossHubTransferThreshold   = 2 * time.Hour
)

type AlertSeverity string

const (
	SeverityError   AlertSeverity = "error"
	SeverityWarning AlertSeverity = "warning"
	SeverityInfo    AlertSeverity = "info"
)

// TimelineAlert represents a conflict, tight connection, or lodging gap on a trip timeline.
type TimelineAlert struct {
	ID       string        `json:"id"`
	Severity AlertSeverity `json:"severity"`
	Code     string        `json:"code"` // "overlapping_transit" | "tight_connection_same_hub" | "tight_connection_metro_transfer" | "lodging_checkout_after_departure" | "uncovered_night"
	Title    string        `json:"title"`
	Message  string        `json:"message"`
	Date     string        `json:"date,omitempty"` // YYYY-MM-DD for uncovered_night
	BookingIDs []string    `json:"bookingIds,omitempty"`
}

// MetroTransfer describes an airport/station transfer within the same metro between consecutive legs.
type MetroTransfer struct {
	FromCode        string `json:"fromCode"`
	ToCode          string `json:"toCode"`
	CityCode        string `json:"cityCode"`
	TransferMinutes int    `json:"transferMinutes"`
	IsTight         bool   `json:"isTight"`
}

// TimelineItem represents a single transit leg or lodging stay on the trip timeline.
type TimelineItem struct {
	ID              string         `json:"id"`
	BookingID       string         `json:"bookingId"`
	Kind            string         `json:"kind"` // "transit" | "lodging"
	BookingType     string         `json:"bookingType"`
	Carrier         string         `json:"carrier"`
	VehicleNumber   string         `json:"vehicleNumber"`
	ConfirmationCode string        `json:"confirmationCode"`
	Origin          string         `json:"origin"`
	OriginName      string         `json:"originName"`
	Destination     string         `json:"destination"`
	DestinationName string         `json:"destinationName"`
	OriginCity      string         `json:"originCity"`
	DestCity        string         `json:"destCity"`
	StartUTC        string         `json:"startUtc"`
	EndUTC          string         `json:"endUtc"`
	StartTZ         string         `json:"startTz"`
	EndTZ           string         `json:"endTz"`
	StartShortTZ    string         `json:"startShortTz"`
	EndShortTZ      string         `json:"endShortTz"`
	StartLocal      string         `json:"startLocal"` // e.g. "7:30pm Dec 18"
	EndLocal        string         `json:"endLocal"`   // e.g. "7:15am Dec 19"
	LocalDate       string         `json:"localDate"`  // YYYY-MM-DD in startTz
	EndLocalDate    string         `json:"endLocalDate"`
	MetroTransfer   *MetroTransfer `json:"metroTransfer,omitempty"`
}

// TimelineDay groups timeline items by local calendar date.
type TimelineDay struct {
	Date  string         `json:"date"`  // YYYY-MM-DD
	Label string         `json:"label"` // e.g. "Fri, Dec 18"
	Items []TimelineItem `json:"items"`
}

// Timeline is the full day-by-day itinerary and conflict/gap analysis for a trip.
type Timeline struct {
	TripID        string          `json:"tripId"`
	TripName      string          `json:"tripName"`
	Days          []TimelineDay   `json:"days"`
	Alerts        []TimelineAlert `json:"alerts"`
	CoveredNights []string        `json:"coveredNights,omitempty"`
}

type parsedTimelineItem struct {
	item   TimelineItem
	startT time.Time
	endT   time.Time
}

func formatLocalDisplay(utc time.Time, ianaTZ string) (display string, localDate string, shortTZ string) {
	loc := time.UTC
	if ianaTZ != "" {
		if loaded, err := time.LoadLocation(ianaTZ); err == nil {
			loc = loaded
		}
	}
	local := utc.In(loc)
	short, _ := local.Zone()
	return strings.ToLower(local.Format("3:04pm")) + " " + local.Format("Jan 2"), local.Format("2006-01-02"), short
}

func expandBookingItems(b db.Booking) []parsedTimelineItem {
	lodging := isLodgingType(b.Type)
	if !lodging && len(b.Segments) > 0 {
		out := make([]parsedTimelineItem, 0, len(b.Segments))
		for idx, seg := range b.Segments {
			depTZ := resolveTZ(seg.DepartureTZ, string(b.Type), seg.Origin, seg.OriginName)
			arrTZ := resolveTZ(seg.ArrivalTZ, string(b.Type), seg.Destination, seg.DestinationName)
			depT, ok1 := parseInstant(seg.DepartureUTC, seg.DepartureTime, depTZ)
			arrT, ok2 := parseInstant(seg.ArrivalUTC, seg.ArrivalTime, arrTZ)
			if !ok1 {
				continue
			}
			if !ok2 || arrT.Before(depT) {
				arrT = depT
			}
			startDisp, startDate, startShort := formatLocalDisplay(depT, depTZ)
			endDisp, endDate, endShort := formatLocalDisplay(arrT, arrTZ)
			carrier := seg.Carrier
			if carrier == "" {
				carrier = b.Carrier
			}
			veh := seg.VehicleNumber
			if veh == "" {
				veh = b.VehicleNumber
			}
			id := seg.ID
			if id == "" {
				id = fmt.Sprintf("%s-seg-%d", b.ID, idx)
			}
			out = append(out, parsedTimelineItem{
				startT: depT,
				endT:   arrT,
				item: TimelineItem{
					ID:               id,
					BookingID:        b.ID,
					Kind:             "transit",
					BookingType:      string(b.Type),
					Carrier:          carrier,
					VehicleNumber:    veh,
					ConfirmationCode: b.ConfirmationCode,
					Origin:           seg.Origin,
					OriginName:       seg.OriginName,
					Destination:      seg.Destination,
					DestinationName:  seg.DestinationName,
					OriginCity:       resolveCityCode(string(b.Type), seg.Origin, seg.OriginName),
					DestCity:         resolveCityCode(string(b.Type), seg.Destination, seg.DestinationName),
					StartUTC:         depT.Format(time.RFC3339),
					EndUTC:           arrT.Format(time.RFC3339),
					StartTZ:          depTZ,
					EndTZ:            arrTZ,
					StartShortTZ:     startShort,
					EndShortTZ:       endShort,
					StartLocal:       startDisp,
					EndLocal:         endDisp,
					LocalDate:        startDate,
					EndLocalDate:     endDate,
				},
			})
		}
		if len(out) > 0 {
			return out
		}
	}

	var depTZ, arrTZ, origCity, destCity string
	kind := "transit"
	if lodging {
		kind = "lodging"
		propCity := resolveCityCode(string(b.Type), b.Destination, b.DestinationName)
		if propCity == "" {
			propCity = resolveCityCode(string(b.Type), b.Origin, b.OriginName)
		}
		origCity = propCity
		destCity = propCity
		depTZ = resolveTZ(b.DepartureTZ, string(b.Type), b.Destination, b.DestinationName)
		if depTZ == "UTC" {
			depTZ = resolveTZ(b.ArrivalTZ, string(b.Type), b.Origin, b.OriginName)
		}
		arrTZ = depTZ
	} else {
		origCity = resolveCityCode(string(b.Type), b.Origin, b.OriginName)
		destCity = resolveCityCode(string(b.Type), b.Destination, b.DestinationName)
		depTZ = resolveTZ(b.DepartureTZ, string(b.Type), b.Origin, b.OriginName)
		arrTZ = resolveTZ(b.ArrivalTZ, string(b.Type), b.Destination, b.DestinationName)
	}

	depT, ok1 := parseInstant(b.DepartureUTC, b.DepartureTime, depTZ)
	arrT, ok2 := parseInstant(b.ArrivalUTC, b.ArrivalTime, arrTZ)
	if !ok1 {
		return nil
	}
	if !ok2 || arrT.Before(depT) {
		arrT = depT
	}
	startDisp, startDate, startShort := formatLocalDisplay(depT, depTZ)
	endDisp, endDate, endShort := formatLocalDisplay(arrT, arrTZ)

	return []parsedTimelineItem{{
		startT: depT,
		endT:   arrT,
		item: TimelineItem{
			ID:               b.ID,
			BookingID:        b.ID,
			Kind:             kind,
			BookingType:      string(b.Type),
			Carrier:          b.Carrier,
			VehicleNumber:    b.VehicleNumber,
			ConfirmationCode: b.ConfirmationCode,
			Origin:           b.Origin,
			OriginName:       b.OriginName,
			Destination:      b.Destination,
			DestinationName:  b.DestinationName,
			OriginCity:       origCity,
			DestCity:         destCity,
			StartUTC:         depT.Format(time.RFC3339),
			EndUTC:           arrT.Format(time.RFC3339),
			StartTZ:          depTZ,
			EndTZ:            arrTZ,
			StartShortTZ:     startShort,
			EndShortTZ:       endShort,
			StartLocal:       startDisp,
			EndLocal:         endDisp,
			LocalDate:        startDate,
			EndLocalDate:     endDate,
		},
	}}
}

// BuildTimeline constructs a local-day-bucketed itinerary and detects conflicts,
// metro transfers, and uncovered nights (excluding overnight travel and user overrides).
func BuildTimeline(trip db.Trip, bookings []db.Booking) Timeline {
	var parsed []parsedTimelineItem
	for _, b := range bookings {
		if strings.EqualFold(strings.TrimSpace(b.Status), "cancelled") {
			continue
		}
		parsed = append(parsed, expandBookingItems(b)...)
	}

	sort.SliceStable(parsed, func(i, j int) bool {
		if !parsed[i].startT.Equal(parsed[j].startT) {
			return parsed[i].startT.Before(parsed[j].startT)
		}
		if !parsed[i].endT.Equal(parsed[j].endT) {
			return parsed[i].endT.Before(parsed[j].endT)
		}
		return parsed[i].item.ID < parsed[j].item.ID
	})

	var transit []parsedTimelineItem
	var lodging []parsedTimelineItem
	for _, p := range parsed {
		if p.item.Kind == "lodging" {
			lodging = append(lodging, p)
		} else {
			transit = append(transit, p)
		}
	}

	var alerts []TimelineAlert

	// 1. Transit conflicts & metro transfers
	for i := 1; i < len(transit); i++ {
		prev := transit[i-1]
		curr := &transit[i]
		gap := curr.startT.Sub(prev.endT)

		if gap < 0 {
			alerts = append(alerts, TimelineAlert{
				ID:         fmt.Sprintf("overlap-%s-%s", prev.item.ID, curr.item.ID),
				Severity:   SeverityError,
				Code:       "overlapping_transit",
				Title:      "Overlapping transit legs",
				Message:    fmt.Sprintf("%s (%s → %s) arrives at %s after %s (%s → %s) departs at %s.", prev.item.Carrier, prev.item.Origin, prev.item.Destination, prev.item.EndLocal, curr.item.Carrier, curr.item.Origin, curr.item.Destination, curr.item.StartLocal),
				BookingIDs: []string{prev.item.BookingID, curr.item.BookingID},
			})
			continue
		}

		sameMetro := prev.item.DestCity != "" && prev.item.DestCity == curr.item.OriginCity
		sameCode := strings.EqualFold(strings.TrimSpace(prev.item.Destination), strings.TrimSpace(curr.item.Origin))

		if sameMetro && !sameCode {
			mins := int(gap.Minutes())
			isTight := gap < CrossHubTransferThreshold
			curr.item.MetroTransfer = &MetroTransfer{
				FromCode:        prev.item.Destination,
				ToCode:          curr.item.Origin,
				CityCode:        curr.item.OriginCity,
				TransferMinutes: mins,
				IsTight:         isTight,
			}
			// Keep pointer reflected back into parsed slice
			for k := range parsed {
				if parsed[k].item.ID == curr.item.ID {
					parsed[k].item.MetroTransfer = curr.item.MetroTransfer
				}
			}
			if isTight {
				alerts = append(alerts, TimelineAlert{
					ID:         fmt.Sprintf("metro-tight-%s-%s", prev.item.ID, curr.item.ID),
					Severity:   SeverityError,
					Code:       "tight_connection_metro_transfer",
					Title:      "Tight cross-hub metro transfer",
					Message:    fmt.Sprintf("Only %dm between arriving at %s and departing from %s (recommended ≥ 2h for cross-hub transfers).", mins, prev.item.Destination, curr.item.Origin),
					BookingIDs: []string{prev.item.BookingID, curr.item.BookingID},
				})
			}
		} else if sameCode && gap < SameHubTightThreshold {
			mins := int(gap.Minutes())
			alerts = append(alerts, TimelineAlert{
				ID:         fmt.Sprintf("tight-%s-%s", prev.item.ID, curr.item.ID),
				Severity:   SeverityError,
				Code:       "tight_connection_same_hub",
				Title:      "Tight connection",
				Message:    fmt.Sprintf("Only %dm layover at %s between %s and %s (threshold: 45m).", mins, curr.item.Origin, prev.item.VehicleNumber, curr.item.VehicleNumber),
				BookingIDs: []string{prev.item.BookingID, curr.item.BookingID},
			})
		}
	}

	// 2. Lodging checkout after next outbound departure (Warning)
	for _, stay := range lodging {
		for _, leg := range transit {
			if leg.startT.After(stay.startT) && leg.startT.Before(stay.endT) &&
				stay.item.DestCity != "" && stay.item.DestCity == leg.item.OriginCity {
				alerts = append(alerts, TimelineAlert{
					ID:         fmt.Sprintf("checkout-%s-%s", stay.item.ID, leg.item.ID),
					Severity:   SeverityWarning,
					Code:       "lodging_checkout_after_departure",
					Title:      "Lodging checkout after departure",
					Message:    fmt.Sprintf("%s checkout (%s) is after %s departs at %s.", stay.item.Carrier, stay.item.EndLocal, leg.item.Carrier, leg.item.StartLocal),
					BookingIDs: []string{stay.item.BookingID, leg.item.BookingID},
				})
				break
			}
		}
	}

	// 3. Uncovered nights (Info), excluding lodging nights, overnight travel nights, and dismissed nights.
	//    Note: Missing onward/return transport is intentionally ignored per spec.
	coveredDates := make(map[string]bool)
	for _, d := range trip.CoveredNights {
		coveredDates[strings.TrimSpace(d)] = true
	}

	for _, stay := range lodging {
		d1, err1 := time.Parse("2006-01-02", stay.item.LocalDate)
		d2, err2 := time.Parse("2006-01-02", stay.item.EndLocalDate)
		if err1 == nil && err2 == nil {
			for cur := d1; cur.Before(d2); cur = cur.AddDate(0, 0, 1) {
				coveredDates[cur.Format("2006-01-02")] = true
			}
		}
	}

	// Overnight travel nights: if a transit leg departs on local date D1 and arrives on a later date D2 (> D1)
	// or spans midnight UTC across >= 4 hours, treat D1 (through D2-1) as covered by overnight travel.
	for _, leg := range transit {
		d1, err1 := time.Parse("2006-01-02", leg.item.LocalDate)
		d2, err2 := time.Parse("2006-01-02", leg.item.EndLocalDate)
		if err1 == nil && err2 == nil && d2.After(d1) {
			for cur := d1; cur.Before(d2); cur = cur.AddDate(0, 0, 1) {
				coveredDates[cur.Format("2006-01-02")] = true
			}
		}
		// Handle Date-Line overnight westbound or short-clock cases where UTC crosses midnight for >= 4h
		if leg.endT.Sub(leg.startT) >= 4*time.Hour {
			depDateUTC := leg.startT.UTC().Format("2006-01-02")
			arrDateUTC := leg.endT.UTC().Format("2006-01-02")
			if arrDateUTC > depDateUTC && leg.item.LocalDate != "" {
				// Only mark covered if departure was evening (>=18:00 local) or arrival next local morning
				if loc, err := time.LoadLocation(leg.item.StartTZ); err == nil {
					if leg.startT.In(loc).Hour() >= 18 {
						coveredDates[leg.item.LocalDate] = true
					}
				}
			}
		}
	}

	if len(parsed) > 0 {
		tripStartDate := parsed[0].item.LocalDate
		tripEndDate := parsed[0].item.EndLocalDate
		for _, p := range parsed[1:] {
			if p.item.LocalDate != "" && p.item.LocalDate < tripStartDate {
				tripStartDate = p.item.LocalDate
			}
			if p.item.EndLocalDate != "" && p.item.EndLocalDate > tripEndDate {
				tripEndDate = p.item.EndLocalDate
			}
		}
		if dStart, err1 := time.Parse("2006-01-02", tripStartDate); err1 == nil {
			if dEnd, err2 := time.Parse("2006-01-02", tripEndDate); err2 == nil && dEnd.After(dStart) {
				for cur := dStart; cur.Before(dEnd); cur = cur.AddDate(0, 0, 1) {
					ds := cur.Format("2006-01-02")
					if !coveredDates[ds] {
						alerts = append(alerts, TimelineAlert{
							ID:       "uncovered-" + ds,
							Severity: SeverityInfo,
							Code:     "uncovered_night",
							Title:    "Uncovered night",
							Message:  fmt.Sprintf("No lodging booked for night of %s.", cur.Format("Jan 2")),
							Date:     ds,
						})
					}
				}
			}
		}
	}

	// 4. Bucket into ordered local days
	dayMap := make(map[string]*TimelineDay)
	var dayOrder []string
	for _, p := range parsed {
		ds := p.item.LocalDate
		if ds == "" {
			ds = "unscheduled"
		}
		d, exists := dayMap[ds]
		if !exists {
			label := ds
			if t, err := time.Parse("2006-01-02", ds); err == nil {
				label = t.Format("Mon, Jan 2")
			}
			d = &TimelineDay{Date: ds, Label: label}
			dayMap[ds] = d
			dayOrder = append(dayOrder, ds)
		}
		d.Items = append(d.Items, p.item)
	}
	sort.Strings(dayOrder)
	days := make([]TimelineDay, 0, len(dayOrder))
	for _, ds := range dayOrder {
		days = append(days, *dayMap[ds])
	}

	// Unused import guard for traveldata (used via package helpers in grouping.go)
	_ = traveldata.AirportTimezoneLabel

	return Timeline{
		TripID:        trip.ID,
		TripName:      trip.Name,
		Days:          days,
		Alerts:        alerts,
		CoveredNights: trip.CoveredNights,
	}
}

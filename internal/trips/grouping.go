package trips

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"travel-app/internal/db"
	"travel-app/internal/traveldata"
)

const MaxGroupingGap = 7 * 24 * time.Hour

type bookingSpan struct {
	Booking      db.Booking
	StartUTC     time.Time
	EndUTC       time.Time
	OriginCity   string
	DestCity     string
	VisitedCities map[string]bool
	PrimaryCity  string
	IsLodging    bool
}

// GroupingPlan represents the computed unlocked trips and booking -> trip assignments.
type GroupingPlan struct {
	UnlockedTrips     []db.Trip
	BookingTripMap    map[string]string
	LockedTripIDs     map[string]bool
}

func isLodgingType(t db.BookingType) bool {
	norm := t.Normalize()
	return norm == db.BookingTypeHotel || norm == db.BookingTypeAirbnb || norm == db.BookingTypeHomestay
}

func parseInstant(utcISO, localStr, ianaTZ string) (time.Time, bool) {
	if strings.TrimSpace(utcISO) != "" {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(utcISO)); err == nil {
			return t.UTC(), true
		}
	}
	if strings.TrimSpace(localStr) != "" {
		if utc, _, _, err := traveldata.NormalizeLocalTimestamp(localStr, ianaTZ); err == nil {
			if t, err := time.Parse(time.RFC3339, utc); err == nil {
				return t.UTC(), true
			}
		}
		for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02"} {
			if t, err := time.Parse(layout, strings.TrimSpace(localStr)); err == nil {
				return t.UTC(), true
			}
		}
	}
	return time.Time{}, false
}

func resolveCityCode(btype, code, name string) string {
	if res, ok := traveldata.ResolveLocationForType(btype, code, name); ok && res.CityCode != "" {
		return res.CityCode
	}
	if cc := strings.ToUpper(strings.TrimSpace(code)); cc != "" {
		return cc
	}
	return ""
}

func resolveTZ(explicitTZ, btype, code, name string) string {
	if tz := traveldata.ResolveIANATimezone(explicitTZ, code, name); tz != "" {
		return tz
	}
	return "UTC"
}

func buildSpan(b db.Booking) (bookingSpan, bool) {
	lodging := isLodgingType(b.Type)
	visited := make(map[string]bool)

	if len(b.Segments) > 0 && !lodging {
		var startT, endT time.Time
		var origCity, destCity string
		for i, seg := range b.Segments {
			depTZ := resolveTZ(seg.DepartureTZ, string(b.Type), seg.Origin, seg.OriginName)
			arrTZ := resolveTZ(seg.ArrivalTZ, string(b.Type), seg.Destination, seg.DestinationName)
			depT, ok1 := parseInstant(seg.DepartureUTC, seg.DepartureTime, depTZ)
			arrT, ok2 := parseInstant(seg.ArrivalUTC, seg.ArrivalTime, arrTZ)
			if !ok1 || !ok2 {
				continue
			}
			oc := resolveCityCode(string(b.Type), seg.Origin, seg.OriginName)
			dc := resolveCityCode(string(b.Type), seg.Destination, seg.DestinationName)
			if i == 0 || startT.IsZero() || depT.Before(startT) {
				startT = depT
				if origCity == "" {
					origCity = oc
				}
			}
			if endT.IsZero() || arrT.After(endT) {
				endT = arrT
				destCity = dc
			}
			if oc != "" {
				visited[oc] = true
			}
			if dc != "" {
				visited[dc] = true
			}
		}
		if !startT.IsZero() && !endT.IsZero() {
			primary := destCity
			if primary == "" {
				primary = origCity
			}
			return bookingSpan{
				Booking:       b,
				StartUTC:      startT,
				EndUTC:        endT,
				OriginCity:    origCity,
				DestCity:      destCity,
				VisitedCities: visited,
				PrimaryCity:   primary,
				IsLodging:     false,
			}, true
		}
	}

	var depTZ, arrTZ, origCity, destCity string
	if lodging {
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
		return bookingSpan{}, false
	}
	if !ok2 || arrT.Before(depT) {
		arrT = depT
	}
	if origCity != "" {
		visited[origCity] = true
	}
	if destCity != "" {
		visited[destCity] = true
	}
	primary := destCity
	if primary == "" {
		primary = origCity
	}
	return bookingSpan{
		Booking:       b,
		StartUTC:      depT,
		EndUTC:        arrT,
		OriginCity:    origCity,
		DestCity:      destCity,
		VisitedCities: visited,
		PrimaryCity:   primary,
		IsLodging:     lodging,
	}, true
}

func inferHomeCity(spans []bookingSpan) string {
	// A city is inferred as the traveler's home base if it serves as an origin/return hub
	// across multiple independent bookings (at least 2 bookings).
	counts := make(map[string]int)
	earliestOrigin := make(map[string]time.Time)
	for _, sp := range spans {
		if sp.IsLodging {
			continue
		}
		if sp.OriginCity != "" {
			counts[sp.OriginCity]++
			if t, ok := earliestOrigin[sp.OriginCity]; !ok || sp.StartUTC.Before(t) {
				earliestOrigin[sp.OriginCity] = sp.StartUTC
			}
		}
		if sp.DestCity != "" && sp.DestCity != sp.OriginCity {
			counts[sp.DestCity]++
		}
	}
	bestCity := ""
	bestCount := 1
	var bestOrigin time.Time
	for city, cnt := range counts {
		if cnt < 2 || cnt < bestCount {
			continue
		}
		if cnt > bestCount {
			bestCount = cnt
			bestCity = city
			bestOrigin = earliestOrigin[city]
			continue
		}
		// Tie on count: prefer the city that was a trip origin earliest chronologically,
		// falling back to alphabetical order only when origin timestamps are equal/unknown.
		origin := earliestOrigin[city]
		switch {
		case !origin.IsZero() && (bestOrigin.IsZero() || origin.Before(bestOrigin)):
			bestCity, bestOrigin = city, origin
		case !origin.IsZero() && origin.Equal(bestOrigin) && city < bestCity:
			bestCity, bestOrigin = city, origin
		case origin.IsZero() && bestOrigin.IsZero() && city < bestCity:
			bestCity = city
		}
	}
	return bestCity
}

func cityDisplayName(cityCode string) string {
	if cityCode == "" {
		return "Trip"
	}
	if _, aps := traveldata.LookupCityGroup(cityCode); len(aps) > 0 && aps[0].City != "" {
		city := aps[0].City
		if city == "New York City" {
			return "New York"
		}
		return city
	}
	if st, ok := traveldata.LookupStation(cityCode); ok && st.City != "" {
		return st.City
	}
	return cityCode
}

func formatTripName(cluster []bookingSpan, homeCity string) string {
	seen := make(map[string]bool)
	var cities []string
	addCity := func(c string) {
		if c == "" || seen[c] {
			return
		}
		seen[c] = true
		cities = append(cities, cityDisplayName(c))
	}

	for _, sp := range cluster {
		if sp.IsLodging {
			addCity(sp.DestCity)
			continue
		}
		if sp.DestCity != "" && sp.DestCity != homeCity {
			addCity(sp.DestCity)
		}
		if sp.OriginCity != "" && sp.OriginCity != homeCity {
			addCity(sp.OriginCity)
		}
	}
	if len(cities) == 0 && len(cluster) > 0 {
		addCity(cluster[0].DestCity)
		addCity(cluster[0].OriginCity)
	}
	if len(cities) > 2 {
		cities = cities[:2]
	}
	title := strings.Join(cities, " / ")
	if title == "" {
		title = "Trip"
	}

	start := cluster[0].StartUTC
	end := cluster[0].EndUTC
	for _, sp := range cluster[1:] {
		if sp.StartUTC.Before(start) {
			start = sp.StartUTC
		}
		if sp.EndUTC.After(end) {
			end = sp.EndUTC
		}
	}
	if start.Format("Jan 2006") == end.Format("Jan 2006") {
		if start.Day() == end.Day() {
			return fmt.Sprintf("%s · %s", title, start.Format("Jan 2"))
		}
		return fmt.Sprintf("%s · %s–%d", title, start.Format("Jan 2"), end.Day())
	}
	return fmt.Sprintf("%s · %s – %s", title, start.Format("Jan 2"), end.Format("Jan 2"))
}

func deterministicTripID(userID string, cluster []bookingSpan) string {
	ids := make([]string, len(cluster))
	for i, sp := range cluster {
		ids[i] = sp.Booking.ID
	}
	sort.Strings(ids)
	sum := sha1.Sum([]byte(userID + ":" + strings.Join(ids, ",")))
	return "trip-" + hex.EncodeToString(sum[:6])
}

// ComputeGroupingPlan clusters unlocked, non-cancelled bookings into trips using:
//   - Max 7-day gap between consecutive bookings
//   - Metro-area / continuity matching (e.g. LHR + STP -> LON, HND + TYO -> TYO)
//   - Home-city return boundary splitting (returning home starts a new trip on next outbound)
//
// Bookings belonging to locked trips (IsLocked == true) are preserved untouched.
func ComputeGroupingPlan(userID string, existingTrips []db.Trip, bookings []db.Booking) GroupingPlan {
	lockedTrips := make(map[string]db.Trip)
	existingUnlockedByID := make(map[string]db.Trip)
	for _, tr := range existingTrips {
		if tr.IsLocked {
			lockedTrips[tr.ID] = tr
		} else {
			existingUnlockedByID[tr.ID] = tr
		}
	}

	var unlockedSpans []bookingSpan
	for _, b := range bookings {
		if strings.EqualFold(strings.TrimSpace(b.Status), "cancelled") {
			continue
		}
		if b.TripID != "" {
			if _, isLocked := lockedTrips[b.TripID]; isLocked {
				continue
			}
		}
		if sp, ok := buildSpan(b); ok {
			unlockedSpans = append(unlockedSpans, sp)
		}
	}

	sort.SliceStable(unlockedSpans, func(i, j int) bool {
		if !unlockedSpans[i].StartUTC.Equal(unlockedSpans[j].StartUTC) {
			return unlockedSpans[i].StartUTC.Before(unlockedSpans[j].StartUTC)
		}
		return unlockedSpans[i].Booking.ID < unlockedSpans[j].Booking.ID
	})

	homeCity := inferHomeCity(unlockedSpans)

	var clusters [][]bookingSpan
	for _, sp := range unlockedSpans {
		if len(clusters) == 0 {
			clusters = append(clusters, []bookingSpan{sp})
			continue
		}

		cur := clusters[len(clusters)-1]
		if shouldJoinCluster(cur, sp, homeCity) {
			clusters[len(clusters)-1] = append(cur, sp)
		} else {
			clusters = append(clusters, []bookingSpan{sp})
		}
	}

	plan := GroupingPlan{
		BookingTripMap: make(map[string]string, len(unlockedSpans)),
		LockedTripIDs:  make(map[string]bool, len(lockedTrips)),
	}
	for id := range lockedTrips {
		plan.LockedTripIDs[id] = true
	}

	for _, cluster := range clusters {
		tid := deterministicTripID(userID, cluster)
		// Preserve any user-dismissed nights if this exact unlocked cluster already existed.
		var coveredNights []string
		if prev, ok := existingUnlockedByID[tid]; ok {
			coveredNights = prev.CoveredNights
		} else {
			for _, sp := range cluster {
				if sp.Booking.TripID != "" {
					if prev, ok := existingUnlockedByID[sp.Booking.TripID]; ok && len(prev.CoveredNights) > 0 {
						coveredNights = prev.CoveredNights
						break
					}
				}
			}
		}

		start := cluster[0].StartUTC
		end := cluster[0].EndUTC
		for _, sp := range cluster {
			if sp.StartUTC.Before(start) {
				start = sp.StartUTC
			}
			if sp.EndUTC.After(end) {
				end = sp.EndUTC
			}
			plan.BookingTripMap[sp.Booking.ID] = tid
		}

		plan.UnlockedTrips = append(plan.UnlockedTrips, db.Trip{
			ID:            tid,
			UserID:        userID,
			Name:          formatTripName(cluster, homeCity),
			StartUTC:      start.Format(time.RFC3339),
			EndUTC:        end.Format(time.RFC3339),
			IsLocked:      false,
			CoveredNights: coveredNights,
		})
	}

	return plan
}

func shouldJoinCluster(cluster []bookingSpan, next bookingSpan, homeCity string) bool {
	last := cluster[len(cluster)-1]
	clusterEnd := last.EndUTC
	clusterStart := cluster[0].StartUTC
	clusterVisited := make(map[string]bool)
	for _, sp := range cluster {
		if sp.StartUTC.Before(clusterStart) {
			clusterStart = sp.StartUTC
		}
		if sp.EndUTC.After(clusterEnd) {
			clusterEnd = sp.EndUTC
		}
		for c := range sp.VisitedCities {
			clusterVisited[c] = true
		}
	}

	// 1. Date tolerance: max 7 days between cluster span and next booking.
	gap := next.StartUTC.Sub(clusterEnd)
	if gap > MaxGroupingGap {
		return false
	}

	// 2. Home-city boundary: if the previous leg already returned to homeCity and the next
	// transit booking initiates a brand-new trip departing from homeCity, start a new trip.
	if homeCity != "" && !last.IsLodging && !next.IsLodging &&
		last.DestCity == homeCity && next.OriginCity == homeCity && next.DestCity != homeCity {
		return false
	}

	// 3. Metro-area / continuity match:
	//    - Next overlaps with cluster AND shares a non-home metro (or is lodging at a visited city)
	//    - Next connects directly via a shared visited metro (e.g., LHR <-> STP both map to LON, or HND <-> TYO)
	//    - Next departs from any visited non-home metro in the cluster (open-jaw/side-trip rail/flight)
	for c := range next.VisitedCities {
		if c == "" || c == homeCity {
			continue
		}
		if clusterVisited[c] {
			return true
		}
	}

	// If no non-home match, still allow chaining if next directly departs from the last destination
	// within the 7-day window (and wasn't stopped by the home-city boundary above).
	if !last.IsLodging && !next.IsLodging && last.DestCity != "" && last.DestCity == next.OriginCity {
		return true
	}

	return false
}

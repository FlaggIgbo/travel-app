package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"travel-app/internal/db"
	"travel-app/internal/trips"
)

// TripWithBookings bundles a persisted trip with its enriched bookings and computed timeline.
type TripWithBookings struct {
	db.Trip
	Bookings []BookingWithBenefits `json:"bookings"`
	Timeline *trips.Timeline       `json:"timeline,omitempty"`
}

// RecomputeUserTrips clusters unlocked, non-cancelled bookings for userID into persisted trips.
func (a *API) RecomputeUserTrips(userID string) error {
	if a.DB == nil || strings.TrimSpace(userID) == "" {
		return nil
	}
	existingTrips, err := a.DB.ListTrips(userID)
	if err != nil {
		return err
	}
	bookings, err := a.DB.ListBookings(userID, "", "", "")
	if err != nil {
		return err
	}
	for i := range bookings {
		normalizeBookingTimestamps(&bookings[i])
	}
	plan := trips.ComputeGroupingPlan(userID, existingTrips, bookings)
	return a.DB.ReplaceUnlockedTripAssignments(userID, plan.UnlockedTrips, plan.BookingTripMap)
}

func (a *API) buildUserTripsResponse(userID string) ([]TripWithBookings, []BookingWithBenefits, error) {
	allTrips, err := a.DB.ListTrips(userID)
	if err != nil {
		return nil, nil, err
	}
	bookings, err := a.DB.ListBookings(userID, "", "", "")
	if err != nil {
		return nil, nil, err
	}
	statuses, _ := a.DB.ListLoyaltyStatuses(userID)
	cards, _ := a.DB.ListPaymentCards(userID)

	byTrip := make(map[string][]BookingWithBenefits)
	rawByTrip := make(map[string][]db.Booking)
	var unassigned []BookingWithBenefits
	for _, b := range bookings {
		enriched := a.enrichBooking(userID, b, statuses, cards)
		if b.TripID != "" && !strings.EqualFold(b.Status, "cancelled") {
			byTrip[b.TripID] = append(byTrip[b.TripID], enriched)
			rawByTrip[b.TripID] = append(rawByTrip[b.TripID], enriched.Booking)
		} else {
			unassigned = append(unassigned, enriched)
		}
	}

	out := make([]TripWithBookings, 0, len(allTrips))
	for _, tr := range allTrips {
		tl := trips.BuildTimeline(tr, rawByTrip[tr.ID])
		tb := TripWithBookings{
			Trip:     tr,
			Bookings: byTrip[tr.ID],
			Timeline: &tl,
		}
		if tb.Bookings == nil {
			tb.Bookings = []BookingWithBenefits{}
		}
		out = append(out, tb)
	}
	return out, unassigned, nil
}

// GetTripTimeline handles GET /api/trips/:id/timeline
func (a *API) GetTripTimeline(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	tripID := c.Param("id")
	tr, err := a.DB.GetTrip(user.ID, tripID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch trip"})
		return
	}
	if tr == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Trip not found"})
		return
	}
	allBookings, err := a.DB.ListBookings(user.ID, "", "", "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load trip bookings"})
		return
	}
	var tripBookings []db.Booking
	for _, b := range allBookings {
		if b.TripID == tripID {
			normalizeBookingTimestamps(&b)
			tripBookings = append(tripBookings, b)
		}
	}
	tl := trips.BuildTimeline(*tr, tripBookings)
	c.JSON(http.StatusOK, tl)
}

// MarkTripNightCovered handles POST /api/trips/:id/covered-nights
func (a *API) MarkTripNightCovered(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	tripID := c.Param("id")
	var req struct {
		Date string `json:"date" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(strings.TrimSpace(req.Date)) != 10 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date (YYYY-MM-DD) is required"})
		return
	}
	tr, err := a.DB.GetTrip(user.ID, tripID)
	if err != nil || tr == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Trip not found"})
		return
	}
	targetDate := strings.TrimSpace(req.Date)
	exists := false
	for _, d := range tr.CoveredNights {
		if d == targetDate {
			exists = true
			break
		}
	}
	nights := tr.CoveredNights
	if !exists {
		nights = append(nights, targetDate)
	}
	updated, err := a.DB.UpdateTripCoveredNights(user.ID, tripID, nights)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save covered night"})
		return
	}
	c.JSON(http.StatusOK, updated)
}

// UnmarkTripNightCovered handles DELETE /api/trips/:id/covered-nights/:date
func (a *API) UnmarkTripNightCovered(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	tripID := c.Param("id")
	targetDate := strings.TrimSpace(c.Param("date"))
	tr, err := a.DB.GetTrip(user.ID, tripID)
	if err != nil || tr == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Trip not found"})
		return
	}
	filtered := make([]string, 0, len(tr.CoveredNights))
	for _, d := range tr.CoveredNights {
		if d != targetDate {
			filtered = append(filtered, d)
		}
	}
	updated, err := a.DB.UpdateTripCoveredNights(user.ID, tripID, filtered)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to remove covered night"})
		return
	}
	c.JSON(http.StatusOK, updated)
}

// ListTrips handles GET /api/trips
func (a *API) ListTrips(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	existingTrips, err := a.DB.ListTrips(user.ID)
	if err == nil && len(existingTrips) == 0 {
		_ = a.RecomputeUserTrips(user.ID)
	}

	tripsList, unassigned, err := a.buildUserTripsResponse(user.ID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list trips: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"trips":      tripsList,
		"unassigned": unassigned,
		"count":      len(tripsList),
	})
}

// RegroupTrips handles POST /api/trips/regroup
func (a *API) RegroupTrips(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	if err := a.RecomputeUserTrips(user.ID); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to regroup trips: " + err.Error()})
		return
	}
	tripsList, unassigned, err := a.buildUserTripsResponse(user.ID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load trips: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"trips":      tripsList,
		"unassigned": unassigned,
		"count":      len(tripsList),
	})
}

// UpdateTrip handles PATCH /api/trips/:id (rename / lock / unlock)
func (a *API) UpdateTrip(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	id := c.Param("id")
	var req struct {
		Name     string `json:"name"`
		IsLocked *bool  `json:"isLocked"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid trip payload: " + err.Error()})
		return
	}
	if req.Name != "" && req.IsLocked == nil {
		locked := true
		req.IsLocked = &locked
	}
	updated, err := a.DB.UpdateTripMeta(user.ID, id, req.Name, req.IsLocked)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update trip: " + err.Error()})
		return
	}
	if updated == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Trip not found"})
		return
	}
	c.JSON(http.StatusOK, updated)
}

// MergeTrips handles POST /api/trips/:id/merge
func (a *API) MergeTrips(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	targetID := c.Param("id")
	var req struct {
		SourceTripID string `json:"sourceTripId" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sourceTripId is required"})
		return
	}
	if req.SourceTripID == targetID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot merge a trip into itself"})
		return
	}

	target, err := a.DB.GetTrip(user.ID, targetID)
	if err != nil || target == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Target trip not found"})
		return
	}
	source, err := a.DB.GetTrip(user.ID, req.SourceTripID)
	if err != nil || source == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Source trip not found"})
		return
	}

	bookings, err := a.DB.ListBookings(user.ID, "", "", "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list bookings"})
		return
	}
	for _, b := range bookings {
		if b.TripID == source.ID {
			if err := a.DB.SetBookingTrip(user.ID, b.ID, target.ID); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reassign booking"})
				return
			}
		}
	}
	locked := true
	_, _ = a.DB.UpdateTripMeta(user.ID, target.ID, "", &locked)
	_ = a.DB.DeleteTrip(user.ID, source.ID)
	_ = a.refreshTripBounds(user.ID, target.ID)

	tripsList, unassigned, err := a.buildUserTripsResponse(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload trips"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"trips": tripsList, "unassigned": unassigned})
}

// SplitTrip handles POST /api/trips/:id/split
func (a *API) SplitTrip(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	sourceID := c.Param("id")
	var req struct {
		BookingIDs []string `json:"bookingIds" binding:"required"`
		Name       string   `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.BookingIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bookingIds must be non-empty"})
		return
	}
	source, err := a.DB.GetTrip(user.ID, sourceID)
	if err != nil || source == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Source trip not found"})
		return
	}

	newName := strings.TrimSpace(req.Name)
	if newName == "" {
		newName = source.Name + " (Split)"
	}
	newTrip := db.Trip{
		ID:       "trip-" + uuid.NewString()[:8],
		UserID:   user.ID,
		Name:     newName,
		IsLocked: true,
	}
	if err := a.DB.UpsertTrip(newTrip); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create split trip"})
		return
	}
	for _, bid := range req.BookingIDs {
		if err := a.DB.SetBookingTrip(user.ID, bid, newTrip.ID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to move booking"})
			return
		}
	}
	locked := true
	_, _ = a.DB.UpdateTripMeta(user.ID, source.ID, "", &locked)
	_ = a.refreshTripBounds(user.ID, source.ID)
	_ = a.refreshTripBounds(user.ID, newTrip.ID)

	tripsList, unassigned, err := a.buildUserTripsResponse(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload trips"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"trips": tripsList, "unassigned": unassigned, "createdTripId": newTrip.ID})
}

// AssignBookingToTrip handles POST /api/trips/:id/assign
func (a *API) AssignBookingToTrip(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	targetID := c.Param("id")
	var req struct {
		BookingID string `json:"bookingId" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bookingId is required"})
		return
	}
	target, err := a.DB.GetTrip(user.ID, targetID)
	if err != nil || target == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Target trip not found"})
		return
	}
	existing, err := a.DB.GetBooking(user.ID, req.BookingID)
	if err != nil || existing == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Booking not found"})
		return
	}
	prevTripID := existing.TripID
	if err := a.DB.SetBookingTrip(user.ID, req.BookingID, targetID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to assign booking"})
		return
	}
	locked := true
	_, _ = a.DB.UpdateTripMeta(user.ID, targetID, "", &locked)
	_ = a.refreshTripBounds(user.ID, targetID)
	if prevTripID != "" && prevTripID != targetID {
		_ = a.refreshTripBounds(user.ID, prevTripID)
	}

	tripsList, unassigned, err := a.buildUserTripsResponse(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload trips"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"trips": tripsList, "unassigned": unassigned})
}

func (a *API) refreshTripBounds(userID, tripID string) error {
	tr, err := a.DB.GetTrip(userID, tripID)
	if err != nil || tr == nil {
		return err
	}
	bookings, err := a.DB.ListBookings(userID, "", "", "")
	if err != nil {
		return err
	}
	var minT, maxT time.Time
	for _, b := range bookings {
		if b.TripID != tripID || strings.EqualFold(b.Status, "cancelled") {
			continue
		}
		if b.DepartureUTC != "" {
			if t, err := time.Parse(time.RFC3339, b.DepartureUTC); err == nil {
				if minT.IsZero() || t.Before(minT) {
					minT = t
				}
			}
		}
		if b.ArrivalUTC != "" {
			if t, err := time.Parse(time.RFC3339, b.ArrivalUTC); err == nil {
				if maxT.IsZero() || t.After(maxT) {
					maxT = t
				}
			}
		}
	}
	if !minT.IsZero() {
		tr.StartUTC = minT.UTC().Format(time.RFC3339)
	}
	if !maxT.IsZero() {
		tr.EndUTC = maxT.UTC().Format(time.RFC3339)
	}
	return a.DB.UpsertTrip(*tr)
}

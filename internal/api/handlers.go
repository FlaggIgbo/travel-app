package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
	"travel-app/internal/flightclaw"
	"travel-app/internal/llm"
	"travel-app/internal/places"
	"travel-app/internal/session"
	"travel-app/internal/stays"
	"travel-app/internal/storage"
	"travel-app/internal/traveldata"
)

// SegmentTimezone carries the origin/destination timezone labels for a booking segment.
type SegmentTimezone struct {
	OriginTimezone      string `json:"originTimezone,omitempty"`
	DestinationTimezone string `json:"destinationTimezone,omitempty"`
}

// BookingWithBenefits wraps a Booking with computed airline loyalty/fare benefits, carrier meta, and seat map.
type BookingWithBenefits struct {
	db.Booking
	OriginTimezone      string                      `json:"originTimezone,omitempty"`
	DestinationTimezone string                      `json:"destinationTimezone,omitempty"`
	DestinationCity     string                      `json:"destinationCity,omitempty"`
	CarrierMeta         *traveldata.CarrierMeta     `json:"carrierMeta,omitempty"`
	SeatMap             *traveldata.SeatMapSpec     `json:"seatMap,omitempty"`
	SegmentSeatMaps     []*traveldata.SeatMapSpec   `json:"segmentSeatMaps,omitempty"`
	Benefits            *traveldata.FlightBenefits  `json:"benefits,omitempty"`
	Rewards             *traveldata.BookingRewards  `json:"rewards,omitempty"`
	SegmentBenefits     []traveldata.FlightBenefits `json:"segmentBenefits,omitempty"`
	SegmentTimezones    []SegmentTimezone           `json:"segmentTimezones,omitempty"`
}

func tzLabelFor(ianaTZ, utcISO, fallbackCode, fallbackName string) string {
	tz := strings.TrimSpace(ianaTZ)
	if tz == "" {
		tz = traveldata.ResolveIANATimezone("", fallbackCode, fallbackName)
	}
	if tz != "" && utcISO != "" {
		if t, err := time.Parse(time.RFC3339, utcISO); err == nil {
			if short := traveldata.FormatShortTZAt(tz, t); short != "" {
				return short
			}
		}
	}
	return traveldata.AirportTimezoneLabel(tz, fallbackCode)
}

func resolveDisplayCity(code, name, bookingType string) string {
	upper := strings.ToUpper(strings.TrimSpace(code))
	preferStation := bookingType == "train" || bookingType == "bus"
	normalizeCity := func(c string) string {
		c = strings.TrimSpace(c)
		if c == "New York City" {
			return "New York"
		}
		return c
	}

	if upper != "" {
		if preferStation {
			if st, ok := traveldata.LookupStation(upper); ok && st.City != "" {
				return normalizeCity(st.City)
			}
			if ap, ok := traveldata.LookupAirportRecord(upper); ok && ap.City != "" {
				return normalizeCity(ap.City)
			}
		} else {
			if ap, ok := traveldata.LookupAirportRecord(upper); ok && ap.City != "" {
				return normalizeCity(ap.City)
			}
			if st, ok := traveldata.LookupStation(upper); ok && st.City != "" {
				return normalizeCity(st.City)
			}
		}
	}

	for _, cand := range []string{upper, strings.TrimSpace(name)} {
		if cand == "" {
			continue
		}
		if _, aps := traveldata.LookupCityGroup(cand); len(aps) > 0 && aps[0].City != "" {
			return normalizeCity(aps[0].City)
		}
	}
	return ""
}

func destinationCityFor(b db.Booking) string {
	bType := strings.ToLower(strings.TrimSpace(string(b.Type)))
	isLodging := bType == "hotel" || bType == "airbnb" || bType == "homestay"
	if isLodging && strings.TrimSpace(b.Origin) != "" {
		if c := resolveDisplayCity(b.Origin, b.OriginName, bType); c != "" {
			return c
		}
	}
	return resolveDisplayCity(b.Destination, b.DestinationName, bType)
}

func normalizeBookingTimestamps(b *db.Booking) {
	if b == nil {
		return
	}
	bType := strings.ToLower(strings.TrimSpace(string(b.Type)))
	isLodging := bType == "hotel" || bType == "airbnb" || bType == "homestay"

	resolveTZ := func(explicit, code, name string) string {
		if tz := traveldata.ResolveIANATimezone(explicit, code, name); tz != "" {
			return tz
		}
		return ""
	}

	if isLodging {
		// Lodging check-in and check-out occur in the property's timezone.
		lodgingTZ := resolveTZ(b.DepartureTZ, b.Destination, b.DestinationName)
		if lodgingTZ == "" {
			lodgingTZ = resolveTZ(b.ArrivalTZ, b.Origin, b.OriginName)
		}
		if b.DepartureTZ == "" {
			b.DepartureTZ = lodgingTZ
		}
		if b.ArrivalTZ == "" {
			b.ArrivalTZ = lodgingTZ
		}
	} else {
		b.DepartureTZ = resolveTZ(b.DepartureTZ, b.Origin, b.OriginName)
		b.ArrivalTZ = resolveTZ(b.ArrivalTZ, b.Destination, b.DestinationName)
	}

	if b.DepartureTime != "" && b.DepartureTZ != "" {
		if utc, wall, tz, err := traveldata.NormalizeLocalTimestamp(b.DepartureTime, b.DepartureTZ); err == nil {
			b.DepartureUTC = utc
			b.DepartureTime = wall
			b.DepartureTZ = tz
		}
	}
	if b.ArrivalTime != "" && b.ArrivalTZ != "" {
		if utc, wall, tz, err := traveldata.NormalizeLocalTimestamp(b.ArrivalTime, b.ArrivalTZ); err == nil {
			b.ArrivalUTC = utc
			b.ArrivalTime = wall
			b.ArrivalTZ = tz
		}
	}

	for i := range b.Segments {
		seg := &b.Segments[i]
		seg.DepartureTZ = resolveTZ(seg.DepartureTZ, seg.Origin, seg.OriginName)
		seg.ArrivalTZ = resolveTZ(seg.ArrivalTZ, seg.Destination, seg.DestinationName)
		if seg.DepartureTime != "" && seg.DepartureTZ != "" {
			if utc, wall, tz, err := traveldata.NormalizeLocalTimestamp(seg.DepartureTime, seg.DepartureTZ); err == nil {
				seg.DepartureUTC = utc
				seg.DepartureTime = wall
				seg.DepartureTZ = tz
			}
		}
		if seg.ArrivalTime != "" && seg.ArrivalTZ != "" {
			if utc, wall, tz, err := traveldata.NormalizeLocalTimestamp(seg.ArrivalTime, seg.ArrivalTZ); err == nil {
				seg.ArrivalUTC = utc
				seg.ArrivalTime = wall
				seg.ArrivalTZ = tz
			}
		}
	}

	if len(b.Segments) > 0 {
		first := b.Segments[0]
		last := b.Segments[len(b.Segments)-1]
		if first.DepartureUTC != "" {
			b.DepartureUTC = first.DepartureUTC
			b.DepartureTZ = first.DepartureTZ
		}
		if last.ArrivalUTC != "" {
			b.ArrivalUTC = last.ArrivalUTC
			b.ArrivalTZ = last.ArrivalTZ
		}
	}
}

func (a *API) enrichBooking(userID string, b db.Booking, cachedStatuses []db.LoyaltyStatus, cachedCards []db.PaymentCard) BookingWithBenefits {
	// Ensure legacy/un-backfilled bookings still surface normalized UTC/TZ metadata on read.
	if b.DepartureUTC == "" || b.ArrivalUTC == "" || b.DepartureTZ == "" || b.ArrivalTZ == "" {
		normalizeBookingTimestamps(&b)
	}
	out := BookingWithBenefits{Booking: b}
	meta := traveldata.ResolveCarrierMeta(string(b.Type), b.Carrier, b.VehicleNumber, b.AircraftType)
	if meta.LogoURL != "" || meta.ManageBookingURL != "" || meta.AeroLOPAURL != "" {
		out.CarrierMeta = &meta
	}
	out.OriginTimezone = tzLabelFor(b.DepartureTZ, b.DepartureUTC, b.Origin, b.OriginName)
	out.DestinationTimezone = tzLabelFor(b.ArrivalTZ, b.ArrivalUTC, b.Destination, b.DestinationName)
	out.DestinationCity = destinationCityFor(b)
	cards := cachedCards
	if cards == nil {
		cards, _ = a.DB.ListPaymentCards(userID)
	}
	out.SeatMap = traveldata.ResolveVehicleSeatMap(string(b.Type), b.Carrier, b.VehicleNumber, b.AircraftType, b.AircraftName)
	if len(b.Segments) > 0 {
		segSeatMaps := make([]*traveldata.SeatMapSpec, 0, len(b.Segments))
		hasAnySeatMap := false
		for i, seg := range b.Segments {
			carrier := seg.Carrier
			if carrier == "" {
				carrier = b.Carrier
			}
			vehicle := seg.VehicleNumber
			if vehicle == "" {
				vehicle = b.VehicleNumber
			}
			acType := seg.AircraftType
			acName := seg.AircraftName
			if i == 0 && acType == "" {
				acType = b.AircraftType
				if acName == "" {
					acName = b.AircraftName
				}
			}
			sm := traveldata.ResolveVehicleSeatMap(string(b.Type), carrier, vehicle, acType, acName)
			if sm != nil {
				hasAnySeatMap = true
			}
			segSeatMaps = append(segSeatMaps, sm)
		}
		if hasAnySeatMap {
			out.SegmentSeatMaps = segSeatMaps
		}
	}
	if b.Type != db.BookingTypeFlight && b.Type != db.BookingTypePlane {
		out.Rewards = traveldata.ResolveBookingRewards(string(b.Type), b.Origin, b.Destination, b.CabinClass, b.BookingClass, b.Price, b.PaymentCard, cards, nil)
		return out
	}
	statuses := cachedStatuses
	if statuses == nil {
		statuses, _ = a.DB.ListLoyaltyStatuses(userID)
	}
	benefits := traveldata.ResolveFlightBenefits(b.Carrier, b.VehicleNumber, b.CabinClass, b.BookingClass, b.LoyaltyOverride, statuses)
	out.Benefits = &benefits
	out.Rewards = traveldata.ResolveBookingRewards(string(b.Type), b.Origin, b.Destination, b.CabinClass, b.BookingClass, b.Price, b.PaymentCard, cards, &benefits)
	if len(b.Segments) > 0 {
		segBenefits := make([]traveldata.FlightBenefits, 0, len(b.Segments))
		segTimezones := make([]SegmentTimezone, 0, len(b.Segments))
		for _, seg := range b.Segments {
			carrier := seg.Carrier
			if carrier == "" {
				carrier = b.Carrier
			}
			cabin := seg.CabinClass
			if cabin == "" {
				cabin = b.CabinClass
			}
			bc := seg.BookingClass
			if bc == "" {
				bc = b.BookingClass
			}
			segBenefits = append(segBenefits, traveldata.ResolveFlightBenefits(carrier, seg.VehicleNumber, cabin, bc, b.LoyaltyOverride, statuses))
			segTimezones = append(segTimezones, SegmentTimezone{
				OriginTimezone:      tzLabelFor(seg.DepartureTZ, seg.DepartureUTC, seg.Origin, seg.OriginName),
				DestinationTimezone: tzLabelFor(seg.ArrivalTZ, seg.ArrivalUTC, seg.Destination, seg.DestinationName),
			})
		}
		out.SegmentBenefits = segBenefits
		out.SegmentTimezones = segTimezones
	}
	return out
}

// API holds database and service dependencies for travel routes.
type API struct {
	DB         *db.DB
	Sessions   session.Store
	Counters   session.CounterStore
	KV         session.KVStore
	OAuth      *OAuthConfig
	FlightClaw *flightclaw.Client
	Storage    storage.Store
	Geocoder   places.Geocoder
	Stays      stays.Provider
	Gateway    llm.Gateway
}

func (a *API) gateway() llm.Gateway {
	if a != nil && a.Gateway != nil {
		return a.Gateway
	}
	return llm.DefaultGateway()
}

// Healthz handles GET /healthz as a dependency-free liveness check.
func Healthz(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ----------------------------------------------------------------------
// Flight Search Handlers (Function Stubs & TODOs)
// ----------------------------------------------------------------------

// LLMFlightSearch handles POST /api/llm/flights/search
//
// Function Stub:
// Parses the user's natural language request (or structured inputs) and executes
// the LLM flight discovery pipeline.
//
// TODO(api-llm-search):
//  1. Add rate limiting / authentication per user session.
//  2. Stream tokens via Server-Sent Events (SSE) or WebSockets when LLM is generating reasoning.
//  3. Save user search history and preferred airports to session or database.
func (a *API) LLMFlightSearch(c *gin.Context) {
	var req llm.LLMSearchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid flight search parameters: " + err.Error()})
		return
	}

	var profile llm.UserTravelProfile
	ctx := llm.WithGateway(llm.WithKVStore(c.Request.Context(), a.kvStore()), a.gateway())
	if user, ok := currentUser(c); ok {
		ctx = llm.WithChatSessionID(ctx, "flight-search:"+user.ID)
		if a.DB != nil {
			statuses, _ := a.DB.ListLoyaltyStatuses(user.ID)
			cards, _ := a.DB.ListPaymentCards(user.ID)
			profile = llm.UserTravelProfile{
				LoyaltyStatuses: statuses,
				PaymentCards:    cards,
			}
			ctx = llm.WithUserTravelProfile(ctx, profile)
		}
	}

	searcher := a.flightClawSearcherForRequest(c)

	// When the client accepts text/event-stream, parse and validate the intent synchronously first so
	// 422/502/503 return real HTTP status codes before flushing SSE headers.
	if strings.Contains(strings.ToLower(c.GetHeader("Accept")), "text/event-stream") {
		a.streamLLMFlightSearch(c, ctx, req, searcher, profile)
		return
	}

	resp, err := llm.ExecuteLLMFlightSearchWithSearcher(ctx, req, searcher)
	if err != nil {
		_ = c.Error(err)
		writeLLMSearchError(c, err)
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (a *API) streamLLMFlightSearch(
	c *gin.Context,
	ctx context.Context,
	req llm.LLMSearchRequest,
	searcher llm.FlightSearcher,
	profile llm.UserTravelProfile,
) {
	intent, err := llm.PrepareFlightSearchIntent(ctx, req)
	if err != nil {
		_ = c.Error(err)
		writeLLMSearchError(c, err)
		return
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	writeEvent := func(event string, payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, raw)
		c.Writer.Flush()
	}

	writeEvent("intent", intent)
	writeEvent("stage", gin.H{"stage": "fetching", "message": "Searching live fares and routes..."})

	fetched := llm.FetchFlightCandidates(ctx, intent, searcher)
	ranked := llm.RankFlights(intent, fetched.Candidates, profile)

	writeEvent("results", gin.H{
		"queryIntent": intent,
		"results":     ranked,
		"source":      fetched.Source,
		"sourceNote":  fetched.SourceNote,
		"partnerUrl":  fetched.PartnerURL,
	})

	writeEvent("stage", gin.H{"stage": "explaining", "message": "Analyzing loyalty perks and fare trade-offs..."})
	exp := llm.ExplainRankedFlightsWithLLM(ctx, intent, ranked, fetched.Source)

	writeEvent("explanation", exp)
	writeEvent("done", llm.LLMSearchResponse{
		QueryIntent:        *intent,
		Results:            ranked,
		Summary:            exp.Summary,
		Reasoning:          exp.Reasoning,
		SuggestedFollowUps: exp.SuggestedFollowUps,
		Source:             fetched.Source,
		SourceNote:         fetched.SourceNote,
		PartnerURL:         fetched.PartnerURL,
	})
}

func writeLLMSearchError(c *gin.Context, err error) {
	var valErr *llm.IntentValidationError
	if errors.As(err, &valErr) {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, valErr)
		return
	}
	if errors.Is(err, llm.ErrSearcherUnauthorized) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "Your FlightClaw session expired or was revoked. Please reconnect FlightClaw.",
			"code":  "flightclaw_auth_expired",
		})
		return
	}
	if errors.Is(err, llm.ErrCacheUnavailable) {
		// Valkey backs both the request budget and the short-term caches; if it is
		// unreachable we fail closed instead of silently spending provider quota.
		c.Header("Retry-After", "5")
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"error":      "Rate limit or cache temporarily unavailable",
			"retryAfter": 5,
		})
		return
	}
	if errors.Is(err, llm.ErrLLMUnavailable) {
		c.Header("Retry-After", "5")
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"error":      "AI search parser is temporarily unavailable",
			"retryAfter": 5,
		})
		return
	}
	if errors.Is(err, llm.ErrLLMInvalidOutput) {
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{
			"error": "AI search parser returned an invalid response",
		})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "LLM search failed: " + err.Error()})
}

// ----------------------------------------------------------------------
// Bookings Management Handlers (User-Scoped via RequireAuth)
// ----------------------------------------------------------------------

// ListBookings handles GET /api/bookings
//
// Retrieves the authenticated user's travel bookings with optional filtering.
//
// TODO(api-bookings-list):
//  1. Support pagination (offset, limit) for large reservation histories.
//  2. Support sorting by departure_date, price, or carrier.
//  3. Integrate live departure status updates (e.g. flight delays, platform changes).
func (a *API) ListBookings(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	typeFilter := c.Query("type")
	statusFilter := c.Query("status")
	search := c.Query("search")

	bookings, err := a.DB.ListBookings(user.ID, typeFilter, statusFilter, search)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch bookings: " + err.Error()})
		return
	}

	statuses, _ := a.DB.ListLoyaltyStatuses(user.ID)
	cards, _ := a.DB.ListPaymentCards(user.ID)
	enriched := make([]BookingWithBenefits, 0, len(bookings))
	for _, b := range bookings {
		enriched = append(enriched, a.enrichBooking(user.ID, b, statuses, cards))
	}

	c.JSON(http.StatusOK, gin.H{
		"bookings": enriched,
		"count":    len(enriched),
	})
}

// GetBooking handles GET /api/bookings/:id
//
// Retrieves a single reservation owned by the authenticated user.
func (a *API) GetBooking(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	id := c.Param("id")
	booking, err := a.DB.GetBooking(user.ID, id)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error: " + err.Error()})
		return
	}
	if booking == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Booking not found"})
		return
	}

	c.JSON(http.StatusOK, a.enrichBooking(user.ID, *booking, nil, nil))
}

// CreateBooking handles POST /api/bookings
//
// Creates a new flight, bus, train, hotel, or airbnb/homestay reservation for the authenticated user.
func (a *API) CreateBooking(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	var newBooking db.Booking
	if err := c.ShouldBindJSON(&newBooking); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid booking payload: " + err.Error()})
		return
	}

	if newBooking.Type != "" && !newBooking.Type.IsValid() {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid booking type '%s'. Supported types: flight, train, bus, hotel, airbnb, homestay", newBooking.Type)})
		return
	}

	hasRoute := (newBooking.Origin != "" && newBooking.Destination != "") ||
		(len(newBooking.Segments) > 0 && newBooking.Segments[0].Origin != "" && newBooking.Segments[0].Destination != "")
	if newBooking.PassengerName == "" || !hasRoute {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Passenger name, origin, and destination are required"})
		return
	}

	normalizeBookingTimestamps(&newBooking)
	created, err := a.DB.CreateBooking(user.ID, newBooking)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create booking: " + err.Error()})
		return
	}
	_ = a.RecomputeUserTrips(user.ID)
	if refreshed, err := a.DB.GetBooking(user.ID, created.ID); err == nil && refreshed != nil {
		created = refreshed
	}

	c.JSON(http.StatusCreated, a.enrichBooking(user.ID, *created, nil, nil))
}

// UpdateBooking handles PUT /api/bookings/:id
//
// Updates an existing reservation owned by the authenticated user.
func (a *API) UpdateBooking(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	id := c.Param("id")
	var updateData db.Booking
	if err := c.ShouldBindJSON(&updateData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid update payload: " + err.Error()})
		return
	}

	if updateData.Type != "" && !updateData.Type.IsValid() {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid booking type '%s'. Supported types: flight, train, bus, hotel, airbnb, homestay", updateData.Type)})
		return
	}

	normalizeBookingTimestamps(&updateData)
	updated, err := a.DB.UpdateBooking(user.ID, id, updateData)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Booking not found"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update booking: " + err.Error()})
		return
	}
	_ = a.RecomputeUserTrips(user.ID)
	if refreshed, err := a.DB.GetBooking(user.ID, updated.ID); err == nil && refreshed != nil {
		updated = refreshed
	}

	c.JSON(http.StatusOK, a.enrichBooking(user.ID, *updated, nil, nil))
}

// DeleteBooking handles DELETE /api/bookings/:id
//
// Cancels and removes a booking owned by the authenticated user, and removes
// any attached confirmation PDF from object storage.
func (a *API) DeleteBooking(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	id := c.Param("id")
	var pdfKey string
	if existing, err := a.DB.GetBooking(user.ID, id); err == nil && existing != nil {
		pdfKey = strings.TrimSpace(existing.ConfirmationPDFKey)
	}

	if err := a.DB.DeleteBooking(user.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Booking not found"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete booking: " + err.Error()})
		return
	}
	a.deleteStoredConfirmationPDF(c.Request.Context(), user.ID, id, pdfKey)
	_ = a.RecomputeUserTrips(user.ID)

	c.JSON(http.StatusOK, gin.H{"message": "Booking deleted successfully", "id": id})
}

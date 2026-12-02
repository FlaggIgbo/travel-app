package api

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
	"travel-app/internal/llm"
	"travel-app/internal/session"
)

// API holds database and service dependencies for travel routes.
type API struct {
	DB       *db.DB
	Sessions session.Store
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

	// STUB: Call LLM flight pipeline
	resp, err := llm.ExecuteLLMFlightSearch(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "LLM search failed: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, resp)
}

// ----------------------------------------------------------------------
// Bookings Management Handlers (Function Stubs & TODOs)
// ----------------------------------------------------------------------

// ListBookings handles GET /api/bookings
//
// Function Stub:
// Retrieves all travel bookings (flights, trains, buses, hotels, homestays/airbnbs) with optional filtering.
//
// TODO(api-bookings-list):
//  1. Support pagination (offset, limit) for large reservation histories.
//  2. Support sorting by departure_date, price, or carrier.
//  3. Integrate live departure status updates (e.g. flight delays, platform changes).
func (a *API) ListBookings(c *gin.Context) {
	typeFilter := c.Query("type")
	statusFilter := c.Query("status")
	search := c.Query("search")

	bookings, err := a.DB.ListBookings(typeFilter, statusFilter, search)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch bookings: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"bookings": bookings,
		"count":    len(bookings),
	})
}

// GetBooking handles GET /api/bookings/:id
//
// Function Stub:
// Retrieves a single reservation by unique ID.
//
// TODO(api-booking-get):
//  1. Enforce user tenancy / authorization checks.
//  2. Fetch seat map or boarding pass barcode if available.
func (a *API) GetBooking(c *gin.Context) {
	id := c.Param("id")
	booking, err := a.DB.GetBooking(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error: " + err.Error()})
		return
	}
	if booking == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Booking not found"})
		return
	}

	c.JSON(http.StatusOK, booking)
}

// CreateBooking handles POST /api/bookings
//
// Function Stub:
// Creates a new flight, bus, train, hotel, or airbnb/homestay reservation.
//
// TODO(api-booking-create):
//  1. Validate IATA airport / station codes and carrier legitimacy.
//  2. Auto-generate standard PNR / confirmation code if omitted.
//  3. Trigger booking confirmation email/webhook.
//  4. Synchronize with external calendar (Google Calendar / Apple Calendar .ics).
func (a *API) CreateBooking(c *gin.Context) {
	var newBooking db.Booking
	if err := c.ShouldBindJSON(&newBooking); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid booking payload: " + err.Error()})
		return
	}

	if newBooking.Type != "" && !newBooking.Type.IsValid() {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid booking type '%s'. Supported types: flight, train, bus, hotel, airbnb, homestay", newBooking.Type)})
		return
	}

	if newBooking.PassengerName == "" || newBooking.Origin == "" || newBooking.Destination == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Passenger name, origin, and destination are required"})
		return
	}

	created, err := a.DB.CreateBooking(newBooking)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create booking: " + err.Error()})
		return
	}

	c.JSON(http.StatusCreated, created)
}

// UpdateBooking handles PUT /api/bookings/:id
//
// Function Stub:
// Updates an existing reservation (seat assignment, status, notes).
//
// TODO(api-booking-update):
//  1. Calculate change fees or fare differences according to carrier policy.
//  2. Dispatch change notification alert to passenger.
func (a *API) UpdateBooking(c *gin.Context) {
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

	updated, err := a.DB.UpdateBooking(id, updateData)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update booking: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, updated)
}

// DeleteBooking handles DELETE /api/bookings/:id
//
// Function Stub:
// Cancels and removes a booking.
//
// TODO(api-booking-delete):
//  1. Implement soft delete with cancellation reason tracking.
//  2. Check refund eligibility (24-hour rule, flexible ticket rules).
//  3. Release seat inventory back to provider.
func (a *API) DeleteBooking(c *gin.Context) {
	id := c.Param("id")
	if err := a.DB.DeleteBooking(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete booking: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Booking deleted successfully", "id": id})
}

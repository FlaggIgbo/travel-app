package api

import (
	"net/http"
	"strings"
	"time"

	"travel-app/internal/traveldata"

	"github.com/gin-gonic/gin"
)

// LookupFlight handles GET /api/flights/lookup?code=DL112&date=2026-12-14
// Resolves carrier, departure/arrival airports & cities, and departure/arrival times
// in order: 1. FlightAware for requested date, 2. FlightAware for tomorrow, 3. local stub.
func (a *API) LookupFlight(c *gin.Context) {
	code := strings.TrimSpace(c.Query("code"))
	if code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query parameter 'code' is required"})
		return
	}

	date := strings.TrimSpace(c.Query("date"))
	result, ok := traveldata.LookupFlightWithDate(c.Request.Context(), code, date, time.Now())
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "No matching airline or flight found for code: " + code})
		return
	}

	c.JSON(http.StatusOK, result)
}

// CityAirports handles GET /api/airports/city/:code
// Returns constituent airports for a city code (e.g., CHI -> ORD, MDW; NYC -> JFK, LGA, EWR).
func (a *API) CityAirports(c *gin.Context) {
	code := strings.TrimSpace(c.Param("code"))
	airports := traveldata.ResolveCityAirports(code)
	if len(airports) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Unknown city or airport code: " + code})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"cityCode": strings.ToUpper(code),
		"airports": airports,
		"source":   "OpenTravelData / OurAirports",
	})
}

// SearchAirports handles GET /api/airports/search?q=mumbai
// Returns KAYAK-style grouped metro and airport autocomplete matches from the embedded
// OpenTravelData + OurAirports global dataset.
func (a *API) SearchAirports(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		c.JSON(http.StatusOK, gin.H{"groups": []traveldata.AirportSearchGroup{}})
		return
	}
	groups := traveldata.SearchAirports(q, 6)
	c.JSON(http.StatusOK, gin.H{
		"query":  q,
		"groups": groups,
	})
}

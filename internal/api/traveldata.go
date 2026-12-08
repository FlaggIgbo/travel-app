package api

import (
	"net/http"
	"strings"
	"time"

	"travel-app/internal/traveldata"

	"github.com/gin-gonic/gin"
)

// LookupFlight handles GET /api/flights/lookup?code=DL112
// Infers carrier, departure/arrival airports & cities, and departure/arrival times
// from an airline code or flight number using OpenFlights / OpenTravelData / flightsfrom data.
func (a *API) LookupFlight(c *gin.Context) {
	code := strings.TrimSpace(c.Query("code"))
	if code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query parameter 'code' is required"})
		return
	}

	result, ok := traveldata.LookupFlight(code, time.Now())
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
		"source":   "OpenTravelData / OpenFlights",
	})
}

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"travel-app/internal/telemetry"
	"travel-app/internal/traveldata"

	"github.com/gin-gonic/gin"
)

const (
	flightStatusCachePrefix = "flight_status:"
	flightStatusCacheTTL    = 5 * time.Minute
)

func flightStatusCacheKey(code, date string) string {
	cleanCode := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	cleanDate := strings.TrimSpace(date)
	return flightStatusCachePrefix + cleanCode + ":" + cleanDate
}

// LookupFlight handles GET /api/flights/lookup?code=DL112&date=2026-12-14
// Resolves carrier, departure/arrival airports & cities, and departure/arrival times
// in order: 1. Valkey 5m cache, 2. FlightAware for requested date, 3. FlightAware for tomorrow, 4. local stub.
func (a *API) LookupFlight(c *gin.Context) {
	code := strings.TrimSpace(c.Query("code"))
	if code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query parameter 'code' is required"})
		return
	}

	date := strings.TrimSpace(c.Query("date"))
	cacheKey := flightStatusCacheKey(code, date)

	kv := a.kvStore()
	if kv != nil {
		cached, err := kv.GetValue(cacheKey)
		if err != nil {
			telemetry.Log("error", "valkey.flight_status_unavailable", map[string]any{
				"error": err.Error(),
				"code":  code,
			})
			c.Header("Retry-After", "5")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error":      "Rate limit or cache temporarily unavailable",
				"retryAfter": 5,
			})
			return
		}
		if cached != "" {
			var cachedResult traveldata.FlightLookupResult
			if err := json.Unmarshal([]byte(cached), &cachedResult); err == nil {
				c.JSON(http.StatusOK, cachedResult)
				return
			}
		}
	}

	result, ok := traveldata.LookupFlightWithDate(c.Request.Context(), code, date, time.Now())
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "No matching airline or flight found for code: " + code})
		return
	}

	if kv != nil {
		if raw, err := json.Marshal(result); err == nil {
			if setErr := kv.SetValue(cacheKey, string(raw), flightStatusCacheTTL); setErr != nil {
				// Caching is best-effort: never fail a successful upstream lookup
				// because the write failed, but make the degradation observable.
				telemetry.Log("error", "valkey.flight_status_set_failed", map[string]any{
					"error": setErr.Error(),
					"code":  code,
				})
			}
		}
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

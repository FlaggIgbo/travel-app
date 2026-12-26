package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/session"
	"travel-app/internal/telemetry"
)

type rateLimitRoute int

const (
	rateLimitLLMSearch rateLimitRoute = iota
	rateLimitScenarioSearch
	rateLimitFlightLookup
	rateLimitTelemetry
	rateLimitParseConfirmation
)

type rateLimitScope int

const (
	rateLimitByIP rateLimitScope = iota
	rateLimitByUser
	rateLimitByUserOrIP
)

// rateLimitRule is one entry in the live rate-limit configuration table.
// Budgets are operational tuning knobs, not part of the API contract.
type rateLimitRule struct {
	Endpoint   string
	Limit      int64
	Window     time.Duration
	Scope      rateLimitScope
	FailClosed bool
	// AnonymousLimit applies when Scope is rateLimitByUserOrIP and the caller is a
	// signed-out visitor. Zero means "use Limit" (i.e. an anonymous visitor gets the
	// same allowance as a signed-in user).
	AnonymousLimit int64
}

// limitFor returns the request budget for a signed-in user or a signed-out visitor.
func (r rateLimitRule) limitFor(isUser bool) int64 {
	if !isUser && r.Scope == rateLimitByUserOrIP && r.AnonymousLimit > 0 {
		return r.AnonymousLimit
	}
	return r.Limit
}

// rateLimitRules is the single configuration table for the four limited routes.
var rateLimitRules = map[rateLimitRoute]rateLimitRule{
	rateLimitLLMSearch: {
		Endpoint:       "POST /api/llm/flights/search",
		Limit:          10,
		Window:         time.Minute,
		Scope:          rateLimitByUserOrIP,
		FailClosed:     true,
		AnonymousLimit: 6,
	},
	rateLimitScenarioSearch: {
		Endpoint:       "POST /api/llm/scenarios/search",
		Limit:          6,
		Window:         time.Minute,
		Scope:          rateLimitByUserOrIP,
		FailClosed:     true,
		AnonymousLimit: 3,
	},
	rateLimitFlightLookup: {
		Endpoint:   "GET /api/flights/lookup",
		Limit:      20,
		Window:     time.Minute,
		Scope:      rateLimitByIP,
		FailClosed: true,
	},
	rateLimitTelemetry: {
		Endpoint:   "POST /api/telemetry",
		Limit:      60,
		Window:     time.Minute,
		Scope:      rateLimitByIP,
		FailClosed: false,
	},
	rateLimitParseConfirmation: {
		Endpoint:   "POST /api/bookings/parse-confirmation",
		Limit:      5,
		Window:     15 * time.Minute,
		Scope:      rateLimitByUser,
		FailClosed: true,
	},
}

const (
	rateLimitKeyPrefix                    = "rate_limit:"
	rateLimitHashBytes                    = 8
	rateLimitUnavailableRetryAfterSeconds = int64(5)
	rateLimitErrorTooManyRequests         = "Too many requests"
	rateLimitErrorTemporarilyUnavailable  = "Rate limit temporarily unavailable"
)

// counterStore returns the atomic counter implementation for rate limiting.
// Tests may inject Counters directly; production uses the Valkey session store.
func (a *API) counterStore() session.CounterStore {
	if a.Counters != nil {
		return a.Counters
	}
	if store, ok := a.Sessions.(session.CounterStore); ok {
		return store
	}
	return nil
}

func normalizeRateLimitIP(raw string) string {
	trimmed := strings.TrimSpace(raw)
	ip := net.ParseIP(trimmed)
	if ip == nil {
		return trimmed
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	// Group IPv6 addresses by /64, matching typical provider allocations.
	masked := ip.Mask(net.CIDRMask(64, 128))
	if masked == nil {
		return ip.String()
	}
	return masked.String()
}

func rateLimitKey(rule rateLimitRule, rawIdentity string, isUserOption ...bool) string {
	identity := strings.TrimSpace(rawIdentity)
	isUser := rule.Scope == rateLimitByUser
	if len(isUserOption) > 0 {
		isUser = isUserOption[0]
	}
	scopeLabel := "ip"
	if isUser {
		scopeLabel = "user"
	} else {
		identity = normalizeRateLimitIP(identity)
	}
	sum := sha256.Sum256([]byte(identity))
	hash := hex.EncodeToString(sum[:rateLimitHashBytes])
	return rateLimitKeyPrefix + rule.Endpoint + ":" + scopeLabel + ":" + hash
}

func retryAfterSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 1
	}
	seconds := int64((d + time.Second - 1) / time.Second)
	if seconds < 1 {
		return 1
	}
	return seconds
}

func (a *API) rateLimit(route rateLimitRoute) gin.HandlerFunc {
	rule := rateLimitRules[route]
	return func(c *gin.Context) {
		var identity string
		isUser := false
		switch rule.Scope {
		case rateLimitByUser:
			user, ok := currentUser(c)
			if !ok {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
				return
			}
			identity = user.ID
			isUser = true
		case rateLimitByUserOrIP:
			if user, ok := currentUser(c); ok && user != nil && user.ID != "" {
				identity = user.ID
				isUser = true
			} else {
				identity = c.ClientIP()
				isUser = false
			}
		default:
			identity = c.ClientIP()
			isUser = false
		}

		store := a.counterStore()
		if store == nil {
			a.rateLimitUnavailable(c, rule, errors.New("counter store is not configured"))
			return
		}
		count, retryAfter, err := store.IncrementWindow(rateLimitKey(rule, identity, isUser), rule.Window)
		if err != nil {
			a.rateLimitUnavailable(c, rule, err)
			return
		}
		limit := rule.limitFor(isUser)
		if count > limit {
			seconds := retryAfterSeconds(retryAfter)
			telemetry.Log("warn", "ratelimit.exceeded", map[string]any{
				"endpoint":            rule.Endpoint,
				"scope":               map[bool]string{true: "user", false: "ip"}[isUser],
				"retry_after_seconds": seconds,
			})
			c.Header("Retry-After", strconv.FormatInt(seconds, 10))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error":      rateLimitErrorTooManyRequests,
				"retryAfter": seconds,
			})
			return
		}
		c.Next()
	}
}

func (a *API) rateLimitUnavailable(c *gin.Context, rule rateLimitRule, err error) {
	telemetry.Log("error", "ratelimit.unavailable", map[string]any{
		"endpoint":    rule.Endpoint,
		"fail_closed": rule.FailClosed,
		"error":       err.Error(),
	})
	if !rule.FailClosed {
		c.Next()
		return
	}
	c.Header("Retry-After", strconv.FormatInt(rateLimitUnavailableRetryAfterSeconds, 10))
	c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
		"error":      rateLimitErrorTemporarilyUnavailable,
		"retryAfter": rateLimitUnavailableRetryAfterSeconds,
	})
}

// RateLimitLLMSearch limits POST /api/llm/flights/search by user ID or client IP.
func (a *API) RateLimitLLMSearch() gin.HandlerFunc {
	return a.rateLimit(rateLimitLLMSearch)
}

// RateLimitScenarioSearch limits POST /api/llm/scenarios/search by user ID or client IP.
func (a *API) RateLimitScenarioSearch() gin.HandlerFunc {
	return a.rateLimit(rateLimitScenarioSearch)
}

// RateLimitFlightLookup limits GET /api/flights/lookup by client IP.
func (a *API) RateLimitFlightLookup() gin.HandlerFunc {
	return a.rateLimit(rateLimitFlightLookup)
}

// RateLimitTelemetry limits POST /api/telemetry by client IP (fail-open).
func (a *API) RateLimitTelemetry() gin.HandlerFunc {
	return a.rateLimit(rateLimitTelemetry)
}

// RateLimitParseConfirmation limits POST /api/bookings/parse-confirmation by user ID.
func (a *API) RateLimitParseConfirmation() gin.HandlerFunc {
	return a.rateLimit(rateLimitParseConfirmation)
}

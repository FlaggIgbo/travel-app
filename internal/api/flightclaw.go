package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/flightclaw"
	"travel-app/internal/llm"
	"travel-app/internal/session"
	"travel-app/internal/telemetry"
)

const (
	FlightClawOAuthCookieName = "travel_flightclaw_oauth"
	FlightClawAnonCookieName  = "travel_flightclaw_sid"
	flightClawTokenTTL          = 30 * 24 * time.Hour
	flightClawAnonTokenTTL      = 7 * 24 * time.Hour
	flightClawSearchCacheTTL    = 5 * time.Minute
	flightClawStatusCacheTTL    = 60 * time.Second
	flightClawSearchTimeout     = 35 * time.Second
	flightClawTokenKeyPrefix    = "flightclaw_token:"
	flightClawCacheKeyPrefix    = "flightclaw_search:"
	flightClawStatusKeyPrefix   = "flightclaw_status:"
	flightClawStatusConnected   = "connected"
	flightClawStatusExpired     = "expired"
	flightClawStatusUnreachable = "unreachable"
	flightClawStatusDisconnected = "disconnected"
)

type cachedFlightClawStatus struct {
	Connected bool   `json:"connected"`
	Status    string `json:"status"`
	MCPURL    string `json:"mcpUrl"`
	CheckedAt string `json:"checkedAt"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func flightClawStatusCacheKey(tokenKey string) string {
	sum := sha256.Sum256([]byte(tokenKey))
	return flightClawStatusKeyPrefix + hex.EncodeToString(sum[:12])
}

type flightClawOAuthState struct {
	State        string `json:"s"`
	Verifier     string `json:"v"`
	Next         string `json:"n,omitempty"`
	ClientID     string `json:"cid,omitempty"`
	ClientSecret string `json:"cs,omitempty"`
}

// memoryKVStore is a fallback in-memory KVStore used when a test session.Store
// does not implement session.KVStore.
type memoryKVStore struct {
	mu    sync.RWMutex
	items map[string]memKVItem
}

type memKVItem struct {
	val string
	exp time.Time
}

func (m *memoryKVStore) GetValue(key string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	it, ok := m.items[key]
	if !ok || (!it.exp.IsZero() && time.Now().After(it.exp)) {
		return "", nil
	}
	return it.val, nil
}

func (m *memoryKVStore) SetValue(key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items == nil {
		m.items = make(map[string]memKVItem)
	}
	m.items[key] = memKVItem{val: value, exp: time.Now().Add(ttl)}
	return nil
}

func (m *memoryKVStore) DeleteValue(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, key)
	return nil
}

var fallbackKV = &memoryKVStore{}

func (a *API) kvStore() session.KVStore {
	if kv, ok := a.Sessions.(session.KVStore); ok && kv != nil {
		return kv
	}
	return fallbackKV
}

func (a *API) flightClawClient() *flightclaw.Client {
	if a.FlightClaw != nil {
		return a.FlightClaw
	}
	return nil
}

func (a *API) flightClawRedirectURI(c *gin.Context) string {
	if a.OAuth != nil && strings.TrimSpace(a.OAuth.BaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(a.OAuth.BaseURL), "/") + "/api/auth/flightclaw/callback"
	}
	scheme := "http"
	if isSecureRequest(c) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/api/auth/flightclaw/callback", scheme, c.Request.Host)
}

func setFlightClawOAuthCookie(c *gin.Context, value string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(FlightClawOAuthCookieName, value, maxAge, "/api/auth/flightclaw", "", isSecureRequest(c), true)
}

func setFlightClawAnonCookie(c *gin.Context, value string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(FlightClawAnonCookieName, value, maxAge, "/", "", isSecureRequest(c), true)
}

func redirectWithFlightClawParam(c *gin.Context, nextPath, key, val string) {
	target := sanitizeNextPath(nextPath)
	if target == "/bookings" && strings.TrimSpace(nextPath) == "" {
		target = "/"
	}
	parsed, err := url.Parse(target)
	if err != nil {
		c.Redirect(http.StatusFound, "/?"+key+"="+url.QueryEscape(val))
		return
	}
	q := parsed.Query()
	q.Set(key, val)
	parsed.RawQuery = q.Encode()
	c.Redirect(http.StatusFound, parsed.String())
}

// flightClawTokenKey resolves the Valkey key for storing the current caller's FlightClaw token.
// Signed-in users store tokens under their user ID; anonymous visitors get an HttpOnly sid cookie.
func (a *API) flightClawTokenKey(c *gin.Context, createAnon bool) (string, time.Duration) {
	if user, err := a.resolveSessionUser(c); err == nil && user != nil {
		return flightClawTokenKeyPrefix + "user:" + user.ID, flightClawTokenTTL
	}
	if sid, err := c.Cookie(FlightClawAnonCookieName); err == nil && strings.TrimSpace(sid) != "" {
		return flightClawTokenKeyPrefix + "sid:" + strings.TrimSpace(sid), flightClawAnonTokenTTL
	}
	if !createAnon {
		return "", 0
	}
	sid, err := generateRandomHex(24)
	if err != nil {
		return "", 0
	}
	setFlightClawAnonCookie(c, sid, int(flightClawAnonTokenTTL.Seconds()))
	return flightClawTokenKeyPrefix + "sid:" + sid, flightClawAnonTokenTTL
}

func (a *API) loadFlightClawToken(c *gin.Context) (*flightclaw.Token, string, time.Duration) {
	key, ttl := a.flightClawTokenKey(c, false)
	if key == "" {
		return nil, "", 0
	}
	if raw, err := a.kvStore().GetValue(key); err == nil && strings.TrimSpace(raw) != "" {
		var tok flightclaw.Token
		if err := json.Unmarshal([]byte(raw), &tok); err == nil && strings.TrimSpace(tok.AccessToken) != "" {
			return &tok, key, ttl
		}
	}
	// If the user connected FlightClaw anonymously and signed in afterwards,
	// migrate the anonymous sid token into their user-scoped key so status stays consistent.
	if strings.HasPrefix(key, flightClawTokenKeyPrefix+"user:") {
		if sid, err := c.Cookie(FlightClawAnonCookieName); err == nil && strings.TrimSpace(sid) != "" {
			anonKey := flightClawTokenKeyPrefix + "sid:" + strings.TrimSpace(sid)
			if raw, err := a.kvStore().GetValue(anonKey); err == nil && strings.TrimSpace(raw) != "" {
				var tok flightclaw.Token
				if err := json.Unmarshal([]byte(raw), &tok); err == nil && strings.TrimSpace(tok.AccessToken) != "" {
					if err := a.saveFlightClawToken(key, &tok, ttl); err == nil {
						_ = a.kvStore().DeleteValue(anonKey)
						_ = a.kvStore().DeleteValue(flightClawStatusCacheKey(anonKey))
					}
					return &tok, key, ttl
				}
			}
		}
	}
	return nil, key, ttl
}

func (a *API) saveFlightClawToken(key string, tok *flightclaw.Token, ttl time.Duration) error {
	raw, err := json.Marshal(tok)
	if err != nil {
		return err
	}
	return a.kvStore().SetValue(key, string(raw), ttl)
}

func (a *API) clearFlightClawTokenAndStatus(key string) {
	if key == "" {
		return
	}
	_ = a.kvStore().DeleteValue(key)
	_ = a.kvStore().DeleteValue(flightClawStatusCacheKey(key))
}

func (a *API) isFlightClawConnected(c *gin.Context) bool {
	tok, _, _ := a.loadFlightClawToken(c)
	if tok == nil || strings.TrimSpace(tok.AccessToken) == "" {
		return false
	}
	// Fast local check for /api/auth/me: treat an expired token with no refresh token as disconnected.
	if tok.IsExpired() && strings.TrimSpace(tok.RefreshToken) == "" {
		return false
	}
	return true
}

// FlightClawStart handles GET /api/auth/flightclaw.
// Performs OAuth 2.1 metadata discovery + dynamic client registration + PKCE S256
// and redirects the browser to FlightClaw's sign-in page.
func logFlightClawOAuthError(stage, code string, err error) {
	fields := map[string]any{
		"stage": stage,
		"code":  code,
	}
	if err != nil {
		fields["error"] = err.Error()
	}
	telemetry.Log("error", "flightclaw.oauth_error", fields)
}

func (a *API) FlightClawStart(c *gin.Context) {
	nextPath := strings.TrimSpace(c.Query("next"))
	if nextPath == "" {
		nextPath = "/"
	}
	nextPath = sanitizeNextPath(nextPath)

	fc := a.flightClawClient()
	if fc == nil {
		logFlightClawOAuthError("start", "not_configured", nil)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "not_configured")
		return
	}

	state, err := generateRandomHex(32)
	if err != nil {
		logFlightClawOAuthError("start", "oauth_failed", err)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "oauth_failed")
		return
	}
	verifier, err := flightclaw.GeneratePKCEVerifier()
	if err != nil {
		logFlightClawOAuthError("start", "oauth_failed", err)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "oauth_failed")
		return
	}

	redirectURI := a.flightClawRedirectURI(c)
	authURL, reg, err := fc.BuildAuthorizeURL(c.Request.Context(), redirectURI, state, verifier)
	if err != nil {
		logFlightClawOAuthError("start", "discovery_failed", err)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "discovery_failed")
		return
	}

	payload := flightClawOAuthState{
		State:        state,
		Verifier:     verifier,
		Next:         nextPath,
		ClientID:     reg.ClientID,
		ClientSecret: reg.ClientSecret,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		logFlightClawOAuthError("start", "oauth_failed", err)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "oauth_failed")
		return
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	setFlightClawOAuthCookie(c, encoded, int(oauthStateTTL.Seconds()))
	c.Redirect(http.StatusFound, authURL)
}

// FlightClawCallback handles GET /api/auth/flightclaw/callback.
// Verifies CSRF state, exchanges the authorization code with PKCE verifier,
// and stores the user's FlightClaw OAuth token in Valkey.
func (a *API) FlightClawCallback(c *gin.Context) {
	stateCookie, cookieErr := c.Cookie(FlightClawOAuthCookieName)
	setFlightClawOAuthCookie(c, "", -1)

	nextPath := "/"
	var st *flightClawOAuthState
	if cookieErr == nil && stateCookie != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(stateCookie); err == nil {
			var parsed flightClawOAuthState
			if err := json.Unmarshal(raw, &parsed); err == nil {
				st = &parsed
				if parsed.Next != "" {
					nextPath = sanitizeNextPath(parsed.Next)
				}
			}
		}
	}

	if providerErr := strings.TrimSpace(c.Query("error")); providerErr != "" {
		if providerErr == "access_denied" {
			logFlightClawOAuthError("callback", "access_denied", nil)
			redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "access_denied")
			return
		}
		logFlightClawOAuthError("callback", "oauth_failed", fmt.Errorf("provider error: %s", providerErr))
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "oauth_failed")
		return
	}

	queryState := strings.TrimSpace(c.Query("state"))
	code := strings.TrimSpace(c.Query("code"))
	if st == nil || !constantTimeEqual(st.State, queryState) || code == "" {
		logFlightClawOAuthError("callback", "invalid_state", cookieErr)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "invalid_state")
		return
	}

	fc := a.flightClawClient()
	if fc == nil {
		logFlightClawOAuthError("callback", "not_configured", nil)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "not_configured")
		return
	}

	redirectURI := a.flightClawRedirectURI(c)
	tok, err := fc.ExchangeCode(c.Request.Context(), redirectURI, code, st.Verifier, st.ClientID, st.ClientSecret)
	if err != nil {
		logFlightClawOAuthError("callback", "token_exchange_failed", err)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "token_exchange_failed")
		return
	}

	key, ttl := a.flightClawTokenKey(c, true)
	if key == "" {
		logFlightClawOAuthError("callback", "storage_failed", errors.New("failed to resolve token storage key"))
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "storage_failed")
		return
	}
	if err := a.saveFlightClawToken(key, tok, ttl); err != nil {
		logFlightClawOAuthError("callback", "storage_failed", err)
		redirectWithFlightClawParam(c, nextPath, "flightclaw_error", "storage_failed")
		return
	}
	_ = a.kvStore().DeleteValue(flightClawStatusCacheKey(key))

	redirectWithFlightClawParam(c, nextPath, "flightclaw", "connected")
}

// FlightClawStatus handles GET /api/auth/flightclaw/status.
// When verify=true, it probes FlightClaw's MCP initialize endpoint (with a 60s Valkey cache
// unless force=true) and refreshes/clears stale tokens automatically.
func (a *API) FlightClawStatus(c *gin.Context) {
	mcpURL := ""
	fc := a.flightClawClient()
	if fc != nil {
		mcpURL = fc.MCPURL
	}

	tok, key, ttl := a.loadFlightClawToken(c)
	if tok == nil || strings.TrimSpace(tok.AccessToken) == "" {
		c.JSON(http.StatusOK, cachedFlightClawStatus{
			Connected: false,
			Status:    flightClawStatusDisconnected,
			MCPURL:    mcpURL,
		})
		return
	}

	verify := strings.EqualFold(strings.TrimSpace(c.Query("verify")), "true")
	force := strings.EqualFold(strings.TrimSpace(c.Query("force")), "true")
	nowStr := time.Now().UTC().Format(time.RFC3339)

	if !verify {
		status := flightClawStatusConnected
		connected := true
		reason := ""
		if tok.IsExpired() && strings.TrimSpace(tok.RefreshToken) == "" {
			status = flightClawStatusExpired
			connected = false
			reason = "FlightClaw token expired"
		}
		resp := cachedFlightClawStatus{
			Connected: connected,
			Status:    status,
			MCPURL:    mcpURL,
			Reason:    reason,
		}
		if !tok.ExpiresAt.IsZero() {
			resp.ExpiresAt = tok.ExpiresAt.Format(time.RFC3339)
		}
		c.JSON(http.StatusOK, resp)
		return
	}

	if fc == nil {
		telemetry.Log("warn", "flightclaw.status_check_failed", map[string]any{
			"status": flightClawStatusUnreachable,
			"reason": "client_not_configured",
		})
		c.JSON(http.StatusOK, cachedFlightClawStatus{
			Connected: false,
			Status:    flightClawStatusUnreachable,
			MCPURL:    mcpURL,
			CheckedAt: nowStr,
			Reason:    "FlightClaw client is not configured",
		})
		return
	}

	statusCacheKey := flightClawStatusCacheKey(key)
	if !force {
		if raw, err := a.kvStore().GetValue(statusCacheKey); err == nil && strings.TrimSpace(raw) != "" {
			var cached cachedFlightClawStatus
			if err := json.Unmarshal([]byte(raw), &cached); err == nil && cached.Status != "" {
				c.JSON(http.StatusOK, cached)
				return
			}
		}
	}

	ctx := c.Request.Context()
	// Refresh proactively if expired and we have a refresh token.
	if tok.IsExpired() {
		if strings.TrimSpace(tok.RefreshToken) == "" {
			a.clearFlightClawTokenAndStatus(key)
			telemetry.Log("warn", "flightclaw.status_check_failed", map[string]any{
				"status": flightClawStatusExpired,
				"reason": "token_expired_no_refresh",
			})
			c.JSON(http.StatusOK, cachedFlightClawStatus{
				Connected: false,
				Status:    flightClawStatusExpired,
				MCPURL:    mcpURL,
				CheckedAt: nowStr,
				Reason:    "Your FlightClaw session expired. Please reconnect.",
			})
			return
		}
		refreshed, rErr := fc.RefreshToken(ctx, tok)
		if rErr != nil {
			if errors.Is(rErr, flightclaw.ErrUnauthorized) {
				a.clearFlightClawTokenAndStatus(key)
				telemetry.Log("warn", "flightclaw.status_check_failed", map[string]any{
					"status": flightClawStatusExpired,
					"error":  rErr.Error(),
				})
				c.JSON(http.StatusOK, cachedFlightClawStatus{
					Connected: false,
					Status:    flightClawStatusExpired,
					MCPURL:    mcpURL,
					CheckedAt: nowStr,
					Reason:    "Your FlightClaw session expired. Please reconnect.",
				})
				return
			}
			res := cachedFlightClawStatus{
				Connected: false,
				Status:    flightClawStatusUnreachable,
				MCPURL:    mcpURL,
				CheckedAt: nowStr,
				Reason:    "Could not reach FlightClaw to refresh your session.",
			}
			telemetry.Log("warn", "flightclaw.status_check_failed", map[string]any{
				"status": res.Status,
				"error":  rErr.Error(),
			})
			if raw, err := json.Marshal(res); err == nil {
				_ = a.kvStore().SetValue(statusCacheKey, string(raw), flightClawStatusCacheTTL)
			}
			c.JSON(http.StatusOK, res)
			return
		}
		tok = refreshed
		_ = a.saveFlightClawToken(key, refreshed, ttl)
	}

	probeErr := fc.CheckConnection(ctx, tok.AccessToken)
	if errors.Is(probeErr, flightclaw.ErrUnauthorized) && strings.TrimSpace(tok.RefreshToken) != "" {
		if refreshed, rErr := fc.RefreshToken(ctx, tok); rErr == nil {
			tok = refreshed
			_ = a.saveFlightClawToken(key, refreshed, ttl)
			probeErr = fc.CheckConnection(ctx, tok.AccessToken)
		} else if !errors.Is(rErr, flightclaw.ErrUnauthorized) {
			probeErr = rErr
		}
	}

	res := cachedFlightClawStatus{
		Connected: true,
		Status:    flightClawStatusConnected,
		MCPURL:    mcpURL,
		CheckedAt: nowStr,
	}
	if !tok.ExpiresAt.IsZero() {
		res.ExpiresAt = tok.ExpiresAt.Format(time.RFC3339)
	}
	if probeErr != nil {
		if errors.Is(probeErr, flightclaw.ErrUnauthorized) {
			a.clearFlightClawTokenAndStatus(key)
			res.Connected = false
			res.Status = flightClawStatusExpired
			res.ExpiresAt = ""
			res.Reason = "Your FlightClaw session was rejected or expired. Please reconnect."
		} else {
			res.Connected = false
			res.Status = flightClawStatusUnreachable
			res.Reason = "FlightClaw MCP is currently unreachable."
		}
		telemetry.Log("warn", "flightclaw.status_check_failed", map[string]any{
			"status": res.Status,
			"error":  probeErr.Error(),
		})
	}
	if res.Status != flightClawStatusExpired {
		if raw, err := json.Marshal(res); err == nil {
			_ = a.kvStore().SetValue(statusCacheKey, string(raw), flightClawStatusCacheTTL)
		}
	}
	c.JSON(http.StatusOK, res)
}

// FlightClawDisconnect handles POST /api/auth/flightclaw/disconnect.
func (a *API) FlightClawDisconnect(c *gin.Context) {
	if key, _ := a.flightClawTokenKey(c, false); key != "" {
		a.clearFlightClawTokenAndStatus(key)
	}
	if sid, err := c.Cookie(FlightClawAnonCookieName); err == nil && strings.TrimSpace(sid) != "" {
		a.clearFlightClawTokenAndStatus(flightClawTokenKeyPrefix + "sid:" + strings.TrimSpace(sid))
	}
	setFlightClawAnonCookie(c, "", -1)
	c.JSON(http.StatusOK, gin.H{"connected": false, "status": flightClawStatusDisconnected, "message": "FlightClaw disconnected"})
}

type flightClawRequestSearcher struct {
	api *API
	tok *flightclaw.Token
	key string
	ttl time.Duration
}

func (a *API) flightClawSearcherForRequest(c *gin.Context) llm.FlightSearcher {
	if a.flightClawClient() == nil {
		return nil
	}
	tok, key, ttl := a.loadFlightClawToken(c)
	if tok == nil || strings.TrimSpace(tok.AccessToken) == "" {
		return nil
	}
	return &flightClawRequestSearcher{
		api: a,
		tok: tok,
		key: key,
		ttl: ttl,
	}
}

func flightSearchCacheKey(intent *llm.FlightSearchIntent) string {
	raw := fmt.Sprintf("%s|%s|%s|%s|%s|%d|%v|%d|%d",
		strings.ToUpper(intent.Origin),
		strings.ToUpper(intent.Destination),
		intent.DepartureDate,
		intent.ReturnDate,
		strings.ToLower(intent.CabinClass),
		intent.Passengers,
		intent.DirectOnly,
		intent.CarryOnBags,
		intent.CheckedBags,
	)
	sum := sha256.Sum256([]byte(raw))
	return flightClawCacheKeyPrefix + hex.EncodeToString(sum[:12])
}

func (s *flightClawRequestSearcher) Search(ctx context.Context, intent *llm.FlightSearchIntent) ([]llm.FlightResult, error) {
	cacheKey := flightSearchCacheKey(intent)
	if cached, err := s.api.kvStore().GetValue(cacheKey); err == nil && cached != "" {
		var results []llm.FlightResult
		if err := json.Unmarshal([]byte(cached), &results); err == nil && len(results) > 0 {
			return results, nil
		}
	}

	fc := s.api.flightClawClient()
	tok := s.tok

	// Refresh proactively if expired and a refresh token is available.
	if tok.IsExpired() && strings.TrimSpace(tok.RefreshToken) != "" {
		if refreshed, err := fc.RefreshToken(ctx, tok); err == nil {
			tok = refreshed
			s.tok = refreshed
			_ = s.api.saveFlightClawToken(s.key, refreshed, s.ttl)
		}
	}

	params := flightclaw.SearchParams{
		Origin:        intent.Origin,
		Destination:   intent.Destination,
		DepartureDate: intent.DepartureDate,
		ReturnDate:    intent.ReturnDate,
		CabinClass:    intent.CabinClass,
		Adults:        intent.Passengers,
	}
	if intent.DirectOnly {
		zero := 0
		params.MaxConnections = &zero
	}

	searchStart := time.Now()
	searchCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		searchCtx, cancel = context.WithTimeout(ctx, flightClawSearchTimeout)
		defer cancel()
	}

	offers, err := s.searchWithRefresh(searchCtx, fc, tok, params)
	isTimeout := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
	if !isTimeout && (err != nil || len(offers) == 0) && (len(intent.OriginAirports) > 1 || len(intent.DestinationAirports) > 1) {
		// If FlightClaw rejected a metro code (e.g. NYC/CHI) or returned 0 offers,
		// fan out across constituent airports (e.g. JFK/LGA/EWR x ORD/MDW) in parallel
		// only if we did not already time out against FlightClaw.
		if fanOffers, fanErr := s.searchConstituentAirports(searchCtx, fc, s.tok, intent, params); fanErr == nil && len(fanOffers) > 0 {
			offers = fanOffers
			err = nil
		} else if fanErr != nil {
			elapsed := time.Since(searchStart)
			log.Printf("flightclaw: constituent fan-out %s->%s failed after %s: %v", intent.Origin, intent.Destination, elapsed.Round(time.Millisecond), fanErr)
			telemetry.Log("error", "flightclaw.fanout_failed", map[string]any{
				"origin":      intent.Origin,
				"destination": intent.Destination,
				"duration_ms": float64(elapsed.Microseconds()) / 1000.0,
				"error":       fanErr.Error(),
			})
		}
	}
	if err != nil {
		elapsed := time.Since(searchStart)
		log.Printf("flightclaw: search %s->%s failed after %s: %v", intent.Origin, intent.Destination, elapsed.Round(time.Millisecond), err)
		telemetry.Log("error", "flightclaw.search_failed", map[string]any{
			"origin":      intent.Origin,
			"destination": intent.Destination,
			"is_timeout":  isTimeout,
			"duration_ms": float64(elapsed.Microseconds()) / 1000.0,
			"error":       err.Error(),
		})
		if errors.Is(err, flightclaw.ErrUnauthorized) {
			s.api.clearFlightClawTokenAndStatus(s.key)
			return nil, fmt.Errorf("%w: %v", llm.ErrSearcherUnauthorized, err)
		}
		// Cache unreachable status briefly so the UI reflects the live failure right away.
		if resRaw, mErr := json.Marshal(cachedFlightClawStatus{
			Connected: false,
			Status:    flightClawStatusUnreachable,
			MCPURL:    fc.MCPURL,
			CheckedAt: time.Now().UTC().Format(time.RFC3339),
			Reason:    "FlightClaw live search failed.",
		}); mErr == nil {
			_ = s.api.kvStore().SetValue(flightClawStatusCacheKey(s.key), string(resRaw), flightClawStatusCacheTTL)
		}
		return nil, err
	}
	elapsed := time.Since(searchStart)
	log.Printf("flightclaw: search %s->%s completed with %d offer(s) in %s", intent.Origin, intent.Destination, len(offers), elapsed.Round(time.Millisecond))
	telemetry.Log("info", "flightclaw.search_completed", map[string]any{
		"origin":      intent.Origin,
		"destination": intent.Destination,
		"offer_count": len(offers),
		"duration_ms": float64(elapsed.Microseconds()) / 1000.0,
	})

	results := offersToFlightResults(offers, intent)
	if len(results) > 0 {
		if raw, err := json.Marshal(results); err == nil {
			_ = s.api.kvStore().SetValue(cacheKey, string(raw), flightClawSearchCacheTTL)
		}
	}
	return results, nil
}

func (s *flightClawRequestSearcher) searchWithRefresh(ctx context.Context, fc *flightclaw.Client, tok *flightclaw.Token, params flightclaw.SearchParams) ([]flightclaw.FlightOffer, error) {
	offers, err := fc.SearchFlights(ctx, tok.AccessToken, params)
	if errors.Is(err, flightclaw.ErrUnauthorized) && strings.TrimSpace(tok.RefreshToken) != "" {
		if refreshed, rErr := fc.RefreshToken(ctx, tok); rErr == nil {
			tok = refreshed
			s.tok = refreshed
			_ = s.api.saveFlightClawToken(s.key, refreshed, s.ttl)
			offers, err = fc.SearchFlights(ctx, tok.AccessToken, params)
		}
	}
	return offers, err
}

func (s *flightClawRequestSearcher) searchConstituentAirports(ctx context.Context, fc *flightclaw.Client, tok *flightclaw.Token, intent *llm.FlightSearchIntent, base flightclaw.SearchParams) ([]flightclaw.FlightOffer, error) {
	origins := intent.OriginAirports
	if len(origins) == 0 {
		origins = []string{intent.Origin}
	}
	dests := intent.DestinationAirports
	if len(dests) == 0 {
		dests = []string{intent.Destination}
	}
	// Cap constituent fan-out to at most 3 origins x 2 destinations to stay responsive.
	if len(origins) > 3 {
		origins = origins[:3]
	}
	if len(dests) > 2 {
		dests = dests[:2]
	}

	type pairResult struct {
		offers []flightclaw.FlightOffer
		err    error
	}
	pairs := make([][2]string, 0, len(origins)*len(dests))
	for _, o := range origins {
		for _, d := range dests {
			if strings.EqualFold(o, d) {
				continue
			}
			pairs = append(pairs, [2]string{o, d})
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	ch := make(chan pairResult, len(pairs))
	var wg sync.WaitGroup
	for _, p := range pairs {
		wg.Add(1)
		go func(orig, dst string) {
			defer wg.Done()
			pParams := base
			pParams.Origin = orig
			pParams.Destination = dst
			res, err := fc.SearchFlights(ctx, tok.AccessToken, pParams)
			ch <- pairResult{offers: res, err: err}
		}(p[0], p[1])
	}
	wg.Wait()
	close(ch)

	seen := make(map[string]bool)
	var merged []flightclaw.FlightOffer
	var lastErr error
	for pr := range ch {
		if pr.err != nil {
			lastErr = pr.err
			continue
		}
		for _, o := range pr.offers {
			key := o.ID
			if key == "" {
				key = fmt.Sprintf("%s|%s|%s|%s|%.2f", o.FlightNumber, o.Origin, o.Destination, o.DepartureTime, o.Price)
			}
			if !seen[key] {
				seen[key] = true
				merged = append(merged, o)
			}
		}
	}
	if len(merged) == 0 && lastErr != nil {
		return nil, lastErr
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].Price == 0 {
			return false
		}
		if merged[j].Price == 0 {
			return true
		}
		return merged[i].Price < merged[j].Price
	})
	return merged, nil
}

func offersToFlightResults(offers []flightclaw.FlightOffer, intent *llm.FlightSearchIntent) []llm.FlightResult {
	if len(offers) == 0 {
		return nil
	}

	lowestPrice := offers[0].Price
	for _, o := range offers {
		if o.Price > 0 && (lowestPrice == 0 || o.Price < lowestPrice) {
			lowestPrice = o.Price
		}
	}

	out := make([]llm.FlightResult, 0, len(offers))
	for i, o := range offers {
		tags := []string{}
		if i == 0 {
			tags = append(tags, "Best")
		}
		if o.Price > 0 && o.Price == lowestPrice {
			tags = append(tags, "Cheapest")
		}
		if o.Stops == 0 {
			tags = append(tags, "Nonstop")
		}
		airlineLabel := o.Airline
		hasKnownAirline := airlineLabel != "" && !strings.EqualFold(airlineLabel, "Airline")
		reason := o.Notes
		if reason == "" {
			if o.Stops == 0 {
				if hasKnownAirline {
					reason = fmt.Sprintf("Live nonstop fare on %s via FlightClaw.", airlineLabel)
				} else {
					reason = "Live nonstop fare via FlightClaw."
				}
			} else if o.Stops > 0 {
				if hasKnownAirline {
					reason = fmt.Sprintf("Live %d-stop itinerary on %s via FlightClaw.", o.Stops, airlineLabel)
				} else {
					reason = fmt.Sprintf("Live %d-stop itinerary via FlightClaw.", o.Stops)
				}
			} else {
				if hasKnownAirline {
					reason = fmt.Sprintf("Live fare on %s via FlightClaw.", airlineLabel)
				} else {
					reason = "Live fare via FlightClaw."
				}
			}
		}

		kayakAirline := ""
		if hasKnownAirline && len(o.AirlineCode) == 2 {
			kayakAirline = o.AirlineCode
		}
		kayakURL := llm.BuildKayakSearchURLWithOptions(llm.KayakSearchOptions{
			Origin:        o.Origin,
			Destination:   o.Destination,
			DepartureDate: intent.DepartureDate,
			ReturnDate:    intent.ReturnDate,
			CabinClass:    o.CabinClass,
			Passengers:    intent.Passengers,
			AirlineCode:   kayakAirline,
			NonstopOnly:   o.Stops == 0,
			CarryOnBags:   intent.CarryOnBags,
			CheckedBags:   intent.CheckedBags,
		})
		bookingLink := o.BookingLink
		if bookingLink == "" {
			bookingLink = kayakURL
		}

		out = append(out, llm.FlightResult{
			ID:                      o.ID,
			Airline:                 o.Airline,
			AirlineCode:             o.AirlineCode,
			FlightNumber:            o.FlightNumber,
			Origin:                  o.Origin,
			OriginCity:              o.OriginCity,
			Destination:             o.Destination,
			DestinationCity:         o.DestinationCity,
			DepartureTime:           o.DepartureTime,
			ArrivalTime:             o.ArrivalTime,
			Duration:                o.Duration,
			Stops:                   o.Stops,
			StopAirports:            o.StopAirports,
			Price:                   o.Price,
			Currency:                o.Currency,
			CabinClass:              o.CabinClass,
			BookingLink:             bookingLink,
			PartnerURL:              kayakURL,
			LLMRecommendationReason: reason,
			Tags:                    tags,
		})
	}
	return out
}

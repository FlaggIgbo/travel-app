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
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/flightclaw"
	"travel-app/internal/llm"
	"travel-app/internal/session"
	"travel-app/internal/telemetry"
	"travel-app/internal/traveldata"
)

const (
	FlightClawOAuthCookieName    = "travel_flightclaw_oauth"
	FlightClawAnonCookieName     = "travel_flightclaw_sid"
	flightClawTokenTTL           = 5 * time.Minute
	flightClawAnonCookieTTL      = 7 * 24 * time.Hour
	flightClawSearchCacheTTL     = 5 * time.Minute
	flightClawTokenKeyPrefix     = "flightclaw_token:"
	flightClawCacheKeyPrefix     = "flightclaw_search:"
	flightClawStatusConnected    = "connected"
	flightClawStatusExpired      = "expired"
	flightClawStatusDisconnected = "disconnected"
)

type flightClawStatusResponse struct {
	Connected bool   `json:"connected"`
	Status    string `json:"status"`
	MCPURL    string `json:"mcpUrl"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	Reason    string `json:"reason,omitempty"`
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
	if a.KV != nil {
		return a.KV
	}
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
		return flightClawTokenKeyPrefix + "sid:" + strings.TrimSpace(sid), flightClawTokenTTL
	}
	if !createAnon {
		return "", 0
	}
	sid, err := generateRandomHex(24)
	if err != nil {
		return "", 0
	}
	// Keep the sid cookie longer than the 5-minute Valkey token TTL so the UI can
	// distinguish a returning visitor whose token expired ("Reconnect FlightClaw")
	// from a first-time visitor ("Connect FlightClaw").
	setFlightClawAnonCookie(c, sid, int(flightClawAnonCookieTTL.Seconds()))
	return flightClawTokenKeyPrefix + "sid:" + sid, flightClawTokenTTL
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

func (a *API) clearFlightClawToken(key string) {
	if key == "" {
		return
	}
	_ = a.kvStore().DeleteValue(key)
}

func (a *API) isFlightClawConnected(c *gin.Context) bool {
	tok, _, _ := a.loadFlightClawToken(c)
	return tok != nil && strings.TrimSpace(tok.AccessToken) != ""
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

	redirectWithFlightClawParam(c, nextPath, "flightclaw", "connected")
}

// FlightClawStatus handles GET /api/auth/flightclaw/status.
// Checks whether a FlightClaw token is present in Valkey (5-minute TTL).
func (a *API) FlightClawStatus(c *gin.Context) {
	mcpURL := ""
	if fc := a.flightClawClient(); fc != nil {
		mcpURL = fc.MCPURL
	}

	tok, key, _ := a.loadFlightClawToken(c)
	if tok == nil || strings.TrimSpace(tok.AccessToken) == "" {
		status := flightClawStatusDisconnected
		reason := ""
		if sid, err := c.Cookie(FlightClawAnonCookieName); err == nil && strings.TrimSpace(sid) != "" && key != "" {
			status = flightClawStatusExpired
			reason = "Your FlightClaw session expired. Please reconnect."
		}
		c.JSON(http.StatusOK, flightClawStatusResponse{
			Connected: false,
			Status:    status,
			MCPURL:    mcpURL,
			Reason:    reason,
		})
		return
	}

	resp := flightClawStatusResponse{
		Connected: true,
		Status:    flightClawStatusConnected,
		MCPURL:    mcpURL,
	}
	if !tok.ExpiresAt.IsZero() {
		resp.ExpiresAt = tok.ExpiresAt.Format(time.RFC3339)
	}
	c.JSON(http.StatusOK, resp)
}

// FlightClawDisconnect handles POST /api/auth/flightclaw/disconnect.
func (a *API) FlightClawDisconnect(c *gin.Context) {
	if key, _ := a.flightClawTokenKey(c, false); key != "" {
		a.clearFlightClawToken(key)
	}
	if sid, err := c.Cookie(FlightClawAnonCookieName); err == nil && strings.TrimSpace(sid) != "" {
		a.clearFlightClawToken(flightClawTokenKeyPrefix + "sid:" + strings.TrimSpace(sid))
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

const (
	flightClawLegCacheKeyPrefix       = "flightclaw_leg:"
	defaultFlightClawPromptCallBudget = 4
	defaultFlightClawPromptTimeCap    = 35 * time.Second
	defaultFlightClawPerLegTimeout    = 25 * time.Second
)

// errFlightSearchBudgetExhausted is returned when a prompt exhausts its FlightClaw call budget.
var errFlightSearchBudgetExhausted = errors.New("flight search call budget exhausted")

// flightSearchBudget enforces a hard per-prompt FlightClaw call budget plus a wall-clock
// time cap so a multi-date / multi-airport scenario cannot fan out unbounded.
type flightSearchBudget struct {
	mu            sync.Mutex
	maxCalls      int
	usedCalls     int
	perLegTimeout time.Duration
	deadline      time.Time
}

func newFlightSearchBudget(maxCalls int, timeCap, perLegTimeout time.Duration) *flightSearchBudget {
	if maxCalls <= 0 {
		maxCalls = defaultFlightClawPromptCallBudget
	}
	if timeCap <= 0 {
		timeCap = defaultFlightClawPromptTimeCap
	}
	if perLegTimeout <= 0 {
		perLegTimeout = defaultFlightClawPerLegTimeout
	}
	if perLegTimeout > timeCap {
		perLegTimeout = timeCap
	}
	return &flightSearchBudget{
		maxCalls:      maxCalls,
		perLegTimeout: perLegTimeout,
		deadline:      time.Now().Add(timeCap),
	}
}

func (b *flightSearchBudget) PerLegTimeout() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.perLegTimeout
}

func (b *flightSearchBudget) TryAcquire() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.usedCalls >= b.maxCalls {
		return false
	}
	b.usedCalls++
	return true
}

func (b *flightSearchBudget) CallsMade() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.usedCalls
}

func (b *flightSearchBudget) TimeLeft() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return time.Until(b.deadline)
}

func (b *flightSearchBudget) Remaining() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.maxCalls - b.usedCalls
	if rem < 0 {
		return 0
	}
	return rem
}

func flightLegCacheKey(orig, dest, depDate, retDate, cabin string, adults int, directOnly bool) string {
	raw := fmt.Sprintf("%s|%s|%s|%s|%s|%d|%v",
		strings.ToUpper(strings.TrimSpace(orig)),
		strings.ToUpper(strings.TrimSpace(dest)),
		strings.TrimSpace(depDate),
		strings.TrimSpace(retDate),
		strings.ToLower(strings.TrimSpace(cabin)),
		adults,
		directOnly,
	)
	sum := sha256.Sum256([]byte(raw))
	return flightClawLegCacheKeyPrefix + hex.EncodeToString(sum[:12])
}

func (s *flightClawRequestSearcher) searchLeg(ctx context.Context, fc *flightclaw.Client, tok *flightclaw.Token, p flightclaw.SearchParams, directOnly bool, budget *flightSearchBudget) ([]flightclaw.FlightOffer, error) {
	legKey := flightLegCacheKey(p.Origin, p.Destination, p.DepartureDate, p.ReturnDate, p.CabinClass, p.Adults, directOnly)
	kv := s.api.kvStore()
	if kv != nil {
		cached, err := kv.GetValue(legKey)
		if err != nil {
			return nil, fmt.Errorf("%w: leg cache read failed: %v", llm.ErrCacheUnavailable, err)
		}
		if cached != "" {
			var offers []flightclaw.FlightOffer
			if jsonErr := json.Unmarshal([]byte(cached), &offers); jsonErr == nil && len(offers) > 0 {
				telemetry.Log("info", "flightclaw.leg_cache_hit", map[string]any{
					"origin":      p.Origin,
					"destination": p.Destination,
					"offer_count": len(offers),
				})
				return offers, nil
			}
		}
	}

	if budget != nil && !budget.TryAcquire() {
		return nil, errFlightSearchBudgetExhausted
	}

	// Give each leg a bounded slice of the remaining prompt time cap.
	legCtx := ctx
	if budget != nil {
		remaining := budget.TimeLeft()
		if remaining <= 0 {
			return nil, context.DeadlineExceeded
		}
		perLeg := budget.PerLegTimeout()
		if remaining < perLeg {
			perLeg = remaining
		}
		var cancel context.CancelFunc
		legCtx, cancel = context.WithTimeout(ctx, perLeg)
		defer cancel()
	}

	offers, err := fc.SearchFlights(legCtx, tok.AccessToken, p)
	if err != nil {
		return nil, err
	}

	if kv != nil && len(offers) > 0 {
		if raw, err := json.Marshal(offers); err == nil {
			_ = kv.SetValue(legKey, string(raw), flightClawSearchCacheTTL)
		}
	}
	return offers, nil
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
	kv := s.api.kvStore()
	if kv != nil {
		cached, err := kv.GetValue(cacheKey)
		if err != nil {
			return nil, fmt.Errorf("%w: leg cache read failed: %v", llm.ErrCacheUnavailable, err)
		}
		if cached != "" {
			var results []llm.FlightResult
			if err := json.Unmarshal([]byte(cached), &results); err == nil && len(results) > 0 {
				return results, nil
			}
		}
	}

	fc := s.api.flightClawClient()
	tok := s.tok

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

	hasConstituents := len(intent.OriginAirports) > 1 || len(intent.DestinationAirports) > 1

	callBudget := defaultFlightClawPromptCallBudget
	if envBudget := os.Getenv("FLIGHTCLAW_PROMPT_BUDGET"); envBudget != "" {
		if b, err := strconv.Atoi(envBudget); err == nil && b > 0 {
			callBudget = b
		}
	}
	timeCap := defaultFlightClawPromptTimeCap
	if envTime := os.Getenv("FLIGHTCLAW_TIME_CAP_SECS"); envTime != "" {
		if s, err := strconv.Atoi(envTime); err == nil && s > 0 {
			timeCap = time.Duration(s) * time.Second
		}
	}
	perLegTimeout := defaultFlightClawPerLegTimeout
	if !hasConstituents {
		// Single-airport searches do not fan out, so allow the leg up to the full prompt time cap.
		perLegTimeout = timeCap
	}
	if envLeg := os.Getenv("FLIGHTCLAW_PER_LEG_TIMEOUT_SECS"); envLeg != "" {
		if s, err := strconv.Atoi(envLeg); err == nil && s > 0 {
			perLegTimeout = time.Duration(s) * time.Second
		}
	}

	searchStart := time.Now()
	searchCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		searchCtx, cancel = context.WithTimeout(ctx, timeCap)
		defer cancel()
	}
	budget := newFlightSearchBudget(callBudget, timeCap, perLegTimeout)

	// Step 1: Prefer metro-code / primary route search first (e.g. CHI -> NYC)
	offers, err := s.searchLeg(searchCtx, fc, tok, params, intent.DirectOnly, budget)
	isTimeout := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || searchCtx.Err() != nil

	// Step 2: If metro-code search returned 0 offers or failed, prune smartly under hard budget across constituent hubs
	if !isTimeout && (err != nil || len(offers) == 0) && hasConstituents {
		fanOffers, fanErr := s.searchConstituentAirports(searchCtx, fc, s.tok, intent, params, budget)
		if fanErr == nil && len(fanOffers) > 0 {
			offers = fanOffers
			err = nil
		} else if fanErr != nil && !errors.Is(fanErr, errFlightSearchBudgetExhausted) {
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
			s.api.clearFlightClawToken(s.key)
			return nil, fmt.Errorf("%w: %v", llm.ErrSearcherUnauthorized, err)
		}
		return nil, err
	}
	elapsed := time.Since(searchStart)
	log.Printf("flightclaw: search %s->%s completed with %d offer(s) in %s (calls made: %d)", intent.Origin, intent.Destination, len(offers), elapsed.Round(time.Millisecond), budget.CallsMade())
	telemetry.Log("info", "flightclaw.search_completed", map[string]any{
		"origin":      intent.Origin,
		"destination": intent.Destination,
		"offer_count": len(offers),
		"calls_made":  budget.CallsMade(),
		"duration_ms": float64(elapsed.Microseconds()) / 1000.0,
	})

	results := offersToFlightResults(offers, intent)
	if len(results) > 0 && kv != nil {
		if raw, err := json.Marshal(results); err == nil {
			_ = kv.SetValue(cacheKey, string(raw), flightClawSearchCacheTTL)
		}
	}
	return results, nil
}

func (s *flightClawRequestSearcher) searchConstituentAirports(ctx context.Context, fc *flightclaw.Client, tok *flightclaw.Token, intent *llm.FlightSearchIntent, base flightclaw.SearchParams, budget *flightSearchBudget) ([]flightclaw.FlightOffer, error) {
	origins := intent.OriginAirports
	if len(origins) == 0 {
		origins = []string{intent.Origin}
	}
	dests := intent.DestinationAirports
	if len(dests) == 0 {
		dests = []string{intent.Destination}
	}

	type airportPair struct {
		origin string
		dest   string
		score  int
	}
	pairs := make([]airportPair, 0, len(origins)*len(dests))
	for _, o := range origins {
		for _, d := range dests {
			if strings.EqualFold(o, d) {
				continue
			}
			score := traveldata.AirportPairHubScore(o, d, intent.PreferredAirlines)
			pairs = append(pairs, airportPair{origin: o, dest: d, score: score})
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	// Sort pairs descending by carrier hub priority score (prefer AA hubs like ORD for AA, etc.)
	sort.SliceStable(pairs, func(i, j int) bool {
		return pairs[i].score > pairs[j].score
	})

	seen := make(map[string]bool)
	var merged []flightclaw.FlightOffer
	var lastErr error

	for _, p := range pairs {
		if ctx.Err() != nil {
			break
		}
		// Respect the per-prompt time cap before spending another FlightClaw call.
		if budget != nil && budget.TimeLeft() <= 0 {
			telemetry.Log("warn", "flightclaw.time_cap_pruning", map[string]any{
				"origin":      p.origin,
				"destination": p.dest,
				"calls_made":  budget.CallsMade(),
			})
			break
		}
		// If leg is cached, retrieve without consuming call budget
		legKey := flightLegCacheKey(p.origin, p.dest, base.DepartureDate, base.ReturnDate, base.CabinClass, base.Adults, intent.DirectOnly)
		kv := s.api.kvStore()
		if kv != nil {
			cached, err := kv.GetValue(legKey)
			if err != nil {
				return nil, fmt.Errorf("%w: leg cache read failed: %v", llm.ErrCacheUnavailable, err)
			}
			if cached != "" {
				var cachedOffers []flightclaw.FlightOffer
				if jsonErr := json.Unmarshal([]byte(cached), &cachedOffers); jsonErr == nil && len(cachedOffers) > 0 {
					for _, o := range cachedOffers {
						key := o.ID
						if key == "" {
							key = fmt.Sprintf("%s|%s|%s|%s|%.2f", o.FlightNumber, o.Origin, o.Destination, o.DepartureTime, o.Price)
						}
						if !seen[key] {
							seen[key] = true
							merged = append(merged, o)
						}
					}
					continue
				}
			}
		}

		// If uncached and call budget is exhausted, stop fan-out to stay within budget
		if budget != nil && budget.Remaining() <= 0 {
			telemetry.Log("warn", "flightclaw.budget_exhausted_pruning", map[string]any{
				"origin":      p.origin,
				"destination": p.dest,
				"calls_made":  budget.CallsMade(),
			})
			break
		}

		pParams := base
		pParams.Origin = p.origin
		pParams.Destination = p.dest
		legOffers, legErr := s.searchLeg(ctx, fc, tok, pParams, intent.DirectOnly, budget)
		if legErr != nil {
			if errors.Is(legErr, errFlightSearchBudgetExhausted) {
				break
			}
			lastErr = legErr
			continue
		}
		for _, o := range legOffers {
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

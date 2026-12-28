// Package stays turns a named place to stay into a priced or explicitly unpriced
// lodging span.
//
// Design rules:
//   - Lodging is never invented. If the traveler did not name a place to stay, no
//     stay leg and no nightly rate is added; "hotel is not required" is the default.
//   - If a place is named, we do not ask the user to classify it. We resolve the name
//     and, when a rate provider is available, quote it.
//   - A failed or unavailable provider yields an unpriced quote with a booking search
//     link. Guessing a nightly rate would corrupt every downstream total.
package stays

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"travel-app/internal/places"
)

const (
	defaultXoteloBaseURL = "https://data.xotelo.com"
	defaultStaysAgent    = "travel-app/1.0 (+https://github.com/FlaggIgbo/travel-app)"
	defaultQuoteCacheTTL = 6 * time.Hour
	defaultQuoteCacheMax = 512

	// PricingPriced means a provider returned real rates.
	PricingPriced = "priced"
	// PricingUnpriced means no provider returned rates; the UI must show a link, never a number.
	PricingUnpriced = "unpriced"
)

// RateRequest describes the stay to price. HotelKey is optional: when absent the
// provider resolves it from HotelName (optionally disambiguated by CityHint).
type RateRequest struct {
	HotelName string `json:"hotelName,omitempty"`
	HotelKey  string `json:"hotelKey,omitempty"`
	CityHint  string `json:"cityHint,omitempty"`
	CheckIn   string `json:"checkIn"`  // YYYY-MM-DD
	CheckOut  string `json:"checkOut"` // YYYY-MM-DD
	Adults    int    `json:"adults,omitempty"`
	Rooms     int    `json:"rooms,omitempty"`
	Currency  string `json:"currency,omitempty"`
}

// Quote is a nightly-rate estimate for a stay window. CostUSD fields stay nil when
// PricingStatus is "unpriced".
type Quote struct {
	Provider         string        `json:"provider"`
	HotelName        string        `json:"hotelName,omitempty"`
	HotelKey         string        `json:"hotelKey,omitempty"`
	CheckIn          string        `json:"checkIn,omitempty"`
	CheckOut         string        `json:"checkOut,omitempty"`
	Nights           int           `json:"nights"`
	NightlyUSD       *float64      `json:"nightlyUsd,omitempty"`
	TotalUSD         *float64      `json:"totalUsd,omitempty"`
	Currency         string        `json:"currency,omitempty"`
	PricingStatus    string        `json:"pricingStatus"`
	UnpricedReason   string        `json:"unpricedReason,omitempty"`
	ObservationCount int           `json:"observationCount,omitempty"`
	Links            []places.Link `json:"links,omitempty"`
	RetrievedAt      time.Time     `json:"retrievedAt"`
}

// Provider quotes a stay window. Implementations must never return an invented price:
// an unavailable provider returns an unpriced quote instead of an error.
type Provider interface {
	Rate(ctx context.Context, req RateRequest) Quote
}

// XoteloOptions configures the xotelo-backed provider. Every field is optional.
type XoteloOptions struct {
	BaseURL    string
	UserAgent  string
	APIKey     string
	HTTPClient *http.Client
	CacheTTL   time.Duration
	Now        func() time.Time
}

// XoteloClient quotes hotel rates through xotelo's public hotel-price data API.
//
// Responses are decoded against explicit rate fields and reduced with a median so
// unexpected schema changes fail closed to "unpriced" + a booking link rather than
// turning metadata fields into fabricated prices.
type XoteloClient struct {
	baseURL   string
	userAgent string
	apiKey    string
	client    *http.Client
	now       func() time.Time

	cacheMu    sync.Mutex
	cache      map[string]cachedQuote
	keyCache   map[string]cachedHotelKey
	cacheTTL   time.Duration
	keyFlights *stringFlightGroup
}

type cachedQuote struct {
	quote Quote
	at    time.Time
}

type cachedHotelKey struct {
	key string
	at  time.Time
}

type stringFlightGroup struct {
	mu    sync.Mutex
	calls map[string]*stringFlightCall
}

type stringFlightCall struct {
	done chan struct{}
	val  string
	err  error
}

func newStringFlightGroup() *stringFlightGroup {
	return &stringFlightGroup{calls: make(map[string]*stringFlightCall)}
}

func (g *stringFlightGroup) do(ctx context.Context, key string, fn func(context.Context) (string, error)) (string, error) {
	if g == nil {
		return fn(ctx)
	}
	g.mu.Lock()
	if call, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &stringFlightCall{done: make(chan struct{})}
	g.calls[key] = call
	g.mu.Unlock()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				call.err = fmt.Errorf("stays: panic during lookup: %v", r)
			}
			close(call.done)
			g.mu.Lock()
			delete(g.calls, key)
			g.mu.Unlock()
		}()
		workCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		call.val, call.err = fn(workCtx)
	}()

	select {
	case <-call.done:
		return call.val, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// NewXoteloClient builds a client with defaults applied.
func NewXoteloClient(opts XoteloOptions) *XoteloClient {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = defaultXoteloBaseURL
	}
	agent := strings.TrimSpace(opts.UserAgent)
	if agent == "" {
		agent = defaultStaysAgent
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	ttl := opts.CacheTTL
	if ttl <= 0 {
		ttl = defaultQuoteCacheTTL
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("XOTELO_API_KEY"))
	}
	return &XoteloClient{
		baseURL:    base,
		userAgent:  agent,
		apiKey:     key,
		client:     client,
		now:        now,
		cache:      make(map[string]cachedQuote),
		keyCache:   make(map[string]cachedHotelKey),
		cacheTTL:   ttl,
		keyFlights: newStringFlightGroup(),
	}
}

// ProviderFromEnv returns an xotelo provider unless stays pricing is explicitly
// disabled. It returns nil when disabled so callers emit unpriced stay legs.
func ProviderFromEnv() Provider {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("STAYS_RATES_DISABLED")), "true") {
		return nil
	}
	return NewXoteloClient(XoteloOptions{BaseURL: os.Getenv("XOTELO_BASE_URL")})
}

// Rate always returns a Quote. Provider, transport, and parse failures are reported
// through PricingStatus/UnpricedReason so a solver run never dies on hotel data.
func (c *XoteloClient) Rate(ctx context.Context, req RateRequest) Quote {
	quote := Quote{
		Provider:    "xotelo",
		HotelName:   strings.TrimSpace(req.HotelName),
		HotelKey:    strings.TrimSpace(req.HotelKey),
		CheckIn:     strings.TrimSpace(req.CheckIn),
		CheckOut:    strings.TrimSpace(req.CheckOut),
		Currency:    strings.ToUpper(defaultString(strings.TrimSpace(req.Currency), "USD")),
		RetrievedAt: c.now(),
	}
	quote.Nights = nightsBetween(quote.CheckIn, quote.CheckOut)
	quote.Links = stayLinks(quote.HotelName)

	if quote.Nights <= 0 {
		quote.PricingStatus = PricingUnpriced
		quote.UnpricedReason = "missing_stay_dates"
		return quote
	}
	if quote.HotelName == "" && quote.HotelKey == "" {
		quote.PricingStatus = PricingUnpriced
		quote.UnpricedReason = "no_stay_named"
		return quote
	}
	if quote.Currency != "USD" {
		quote.PricingStatus = PricingUnpriced
		quote.UnpricedReason = "unsupported_currency"
		return quote
	}

	cacheKey := strings.Join([]string{
		strings.ToLower(quote.HotelKey), strings.ToLower(quote.HotelName),
		quote.CheckIn, quote.CheckOut,
		strconv.Itoa(maxInt(req.Adults, 1)), strconv.Itoa(maxInt(req.Rooms, 1)),
		quote.Currency,
	}, "|")
	if cached, ok := c.cached(cacheKey); ok {
		return cached
	}

	if quote.HotelKey == "" {
		key, err := c.resolveHotelKeyCached(ctx, quote.HotelName, strings.TrimSpace(req.CityHint))
		if err != nil || key == "" {
			quote.PricingStatus = PricingUnpriced
			quote.UnpricedReason = "hotel_not_found"
			return quote
		}
		quote.HotelKey = key
	}

	rates, totals, err := c.fetchRates(ctx, quote.HotelKey, req)
	if err != nil {
		quote.PricingStatus = PricingUnpriced
		quote.UnpricedReason = "rate_provider_unavailable"
		return quote
	}
	if len(rates) == 0 && len(totals) > 0 {
		// Some responses only carry stay totals; normalise them to a nightly figure.
		rates = make([]float64, 0, len(totals))
		for _, total := range totals {
			rates = append(rates, total/float64(quote.Nights))
		}
	}
	if len(rates) == 0 {
		quote.PricingStatus = PricingUnpriced
		quote.UnpricedReason = "no_rates_returned"
		return quote
	}

	nightly := median(rates)
	quote.ObservationCount = len(rates)
	quote.NightlyUSD = &nightly
	total := nightly * float64(quote.Nights)
	quote.TotalUSD = &total
	quote.PricingStatus = PricingPriced
	c.store(cacheKey, quote)
	return quote
}

func (c *XoteloClient) resolveHotelKeyCached(ctx context.Context, name, cityHint string) (string, error) {
	searchName, derivedCity := extractPropertySearchQuery(name, cityHint)
	k := strings.ToLower(strings.TrimSpace(searchName)) + "|" + strings.ToLower(strings.TrimSpace(derivedCity))
	if key, ok := c.cachedKey(k); ok {
		return key, nil
	}
	return c.keyFlights.do(ctx, k, func(workCtx context.Context) (string, error) {
		key, err := c.resolveHotelKey(workCtx, searchName, derivedCity)
		if err != nil {
			return "", err
		}
		c.storeKey(k, key)
		return key, nil
	})
}

// extractPropertySearchQuery splits combined "Property Name, Street Address, City"
// strings (e.g. "The Cedar, 12-34 45th Ave, Forest Hills") into the property
// name for hotel search ("The Cedar") and a fallback city hint ("Forest Hills").
func extractPropertySearchQuery(rawName, cityHint string) (string, string) {
	trimmed := strings.TrimSpace(rawName)
	city := strings.TrimSpace(cityHint)
	parts := strings.Split(trimmed, ",")
	if len(parts) < 2 {
		return trimmed, city
	}
	first := strings.TrimSpace(parts[0])
	second := strings.TrimSpace(parts[1])
	if first == "" || startsWithHouseNumber(first) || !startsWithHouseNumber(second) {
		return trimmed, city
	}
	if city == "" && len(parts) >= 3 {
		city = strings.TrimSpace(parts[len(parts)-1])
	}
	return first, city
}

func startsWithHouseNumber(s string) bool {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return false
	}
	tok := strings.Trim(fields[0], "#,")
	if tok == "" {
		return false
	}
	for _, r := range tok {
		if (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return tok[0] >= '0' && tok[0] <= '9'
}

func (c *XoteloClient) resolveHotelKey(ctx context.Context, name, cityHint string) (string, error) {
	params := url.Values{"query": {name}}
	body, err := c.get(ctx, "/api/search", params)
	if err != nil {
		return "", err
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("stays: decode hotel search: %w", err)
	}

	type hotelHit struct {
		key  string
		name string
		addr string
	}
	var hits []hotelHit
	walkJSON(payload, 0, func(m map[string]any) {
		key := firstStringKey(m, "hotel_key", "hotelKey", "key")
		hotelName := firstStringKey(m, "hotel_name", "hotelName", "name", "title")
		if key == "" || hotelName == "" {
			return
		}
		hits = append(hits, hotelHit{
			key:  key,
			name: hotelName,
			addr: firstStringKey(m, "address", "location", "city"),
		})
	})
	if len(hits) == 0 {
		return "", fmt.Errorf("stays: no hotel matches for %q", name)
	}

	want := meaningfulTokens(name)
	if len(want) == 0 {
		want = tokenize(name)
	}
	cityTokens := tokenize(cityHint)

	bestScore := 0 // strictly > 0 token overlap required; never pick an unrelated hotel
	bestKey := ""
	for _, hit := range hits {
		nameOverlap := tokenOverlap(want, tokenize(hit.name))
		if nameOverlap == 0 {
			continue
		}
		score := nameOverlap * 10
		if len(cityTokens) > 0 && tokenOverlap(cityTokens, tokenize(hit.addr)) > 0 {
			score += 5
		}
		if score > bestScore {
			bestScore, bestKey = score, hit.key
		}
	}
	if bestKey == "" {
		return "", fmt.Errorf("stays: no confident hotel match for %q", name)
	}
	return bestKey, nil
}

type xoteloRateItem struct {
	Rate      any `json:"rate"`
	Price     any `json:"price"`
	Total     any `json:"total"`
	StayTotal any `json:"stay_total"`
}

type xoteloRateBucket struct {
	Rates []xoteloRateItem `json:"rates"`
}

// fetchRates decodes xotelo's rate items explicitly (supporting both object and
// array `result` shapes) so non-rate metadata fields such as tax_amount,
// exchange_rate, or total_reviews can never be mistaken for nightly prices.
func (c *XoteloClient) fetchRates(ctx context.Context, hotelKey string, req RateRequest) ([]float64, []float64, error) {
	params := url.Values{
		"hotel_key": {hotelKey},
		"chk_in":    {strings.TrimSpace(req.CheckIn)},
		"chk_out":   {strings.TrimSpace(req.CheckOut)},
		"adults":    {strconv.Itoa(maxInt(req.Adults, 1))},
		"rooms":     {strconv.Itoa(maxInt(req.Rooms, 1))},
		"currency":  {strings.ToUpper(defaultString(strings.TrimSpace(req.Currency), "USD"))},
	}
	body, err := c.get(ctx, "/api/rates", params)
	if err != nil {
		return nil, nil, err
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, nil, fmt.Errorf("stays: decode rates: %w", err)
	}
	trimmed := strings.TrimSpace(string(envelope.Result))
	if trimmed == "" || trimmed == "null" {
		return nil, nil, nil
	}

	var buckets []xoteloRateBucket
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(envelope.Result, &buckets); err != nil {
			return nil, nil, fmt.Errorf("stays: decode rate list: %w", err)
		}
	case '{':
		var single xoteloRateBucket
		if err := json.Unmarshal(envelope.Result, &single); err != nil {
			return nil, nil, fmt.Errorf("stays: decode rate object: %w", err)
		}
		buckets = []xoteloRateBucket{single}
	default:
		return nil, nil, nil
	}

	var rates, totals []float64
	for _, bucket := range buckets {
		for _, item := range bucket.Rates {
			if v, ok := firstPositiveFloat(item.Rate, item.Price); ok {
				rates = append(rates, v)
				continue
			}
			if v, ok := firstPositiveFloat(item.Total, item.StayTotal); ok {
				totals = append(totals, v)
			}
		}
	}
	sort.Float64s(rates)
	sort.Float64s(totals)
	return rates, totals, nil
}

func firstPositiveFloat(values ...any) (float64, bool) {
	for _, v := range values {
		if v == nil {
			continue
		}
		if f, ok := toFloat(v); ok && f > 0 {
			return f, true
		}
	}
	return 0, false
}

func (c *XoteloClient) get(ctx context.Context, path string, params url.Values) ([]byte, error) {
	if c.apiKey != "" {
		params.Set("api_key", c.apiKey)
	}
	endpoint := c.baseURL + path + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		// Unwrap *url.Error so query parameters (including api_key) are never leaked.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, fmt.Errorf("stays: request to %s failed: %w", path, urlErr.Err)
		}
		return nil, fmt.Errorf("stays: request to %s failed: %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("stays: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("stays: provider HTTP %d", resp.StatusCode)
	}
	return body, nil
}

func (c *XoteloClient) cached(key string) (Quote, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	entry, ok := c.cache[key]
	if !ok {
		return Quote{}, false
	}
	if c.now().Sub(entry.at) > c.cacheTTL {
		delete(c.cache, key)
		return Quote{}, false
	}
	return entry.quote, true
}

func (c *XoteloClient) store(key string, quote Quote) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if len(c.cache) >= defaultQuoteCacheMax {
		now := c.now()
		dropped := false
		for k, v := range c.cache {
			if now.Sub(v.at) > c.cacheTTL {
				delete(c.cache, k)
				dropped = true
			}
		}
		if !dropped {
			for k := range c.cache {
				delete(c.cache, k)
				break
			}
		}
	}
	c.cache[key] = cachedQuote{quote: quote, at: c.now()}
}

func (c *XoteloClient) cachedKey(k string) (string, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	entry, ok := c.keyCache[k]
	if !ok {
		return "", false
	}
	if c.now().Sub(entry.at) > c.cacheTTL {
		delete(c.keyCache, k)
		return "", false
	}
	return entry.key, true
}

func (c *XoteloClient) storeKey(k, hotelKey string) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if len(c.keyCache) >= defaultQuoteCacheMax {
		for existing := range c.keyCache {
			delete(c.keyCache, existing)
			break
		}
	}
	c.keyCache[k] = cachedHotelKey{key: hotelKey, at: c.now()}
}

// walkJSON calls fn for every JSON object in the payload, depth-first.
func walkJSON(v any, depth int, fn func(map[string]any)) {
	if depth > 12 {
		return
	}
	switch node := v.(type) {
	case map[string]any:
		fn(node)
		for _, child := range node {
			walkJSON(child, depth+1, fn)
		}
	case []any:
		for _, child := range node {
			walkJSON(child, depth+1, fn)
		}
	}
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		trimmed := strings.TrimSpace(strings.TrimLeft(n, "$€£"))
		trimmed = strings.ReplaceAll(trimmed, ",", "")
		f, err := strconv.ParseFloat(trimmed, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func firstStringKey(m map[string]any, keys ...string) string {
	for _, want := range keys {
		for k, v := range m {
			if !strings.EqualFold(k, want) {
				continue
			}
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func stayLinks(name string) []places.Link {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	q := url.Values{"q": {name}}
	return []places.Link{{
		Label: "Check live hotel prices",
		URL:   "https://www.google.com/travel/hotels?" + q.Encode(),
	}}
}

func nightsBetween(checkIn, checkOut string) int {
	in, errIn := time.Parse("2006-01-02", strings.TrimSpace(checkIn))
	out, errOut := time.Parse("2006-01-02", strings.TrimSpace(checkOut))
	if errIn != nil || errOut != nil {
		return 0
	}
	nights := int(out.Sub(in).Hours() / 24)
	if nights < 0 {
		return 0
	}
	return nights
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	mid := len(values) / 2
	if len(values)%2 == 1 {
		return values[mid]
	}
	return (values[mid-1] + values[mid]) / 2
}

func tokenize(s string) []string {
	cleaned := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return ' '
	}, s)
	return strings.Fields(strings.ToLower(cleaned))
}

func meaningfulTokens(s string) []string {
	stop := map[string]bool{
		"the": true, "a": true, "an": true, "at": true, "in": true, "of": true,
		"hotel": true, "inn": true, "suites": true, "resort": true, "lodge": true,
	}
	var out []string
	for _, tok := range tokenize(s) {
		if len(tok) <= 1 || stop[tok] {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func tokenOverlap(want, have []string) int {
	set := make(map[string]bool, len(have))
	for _, token := range have {
		set[token] = true
	}
	score := 0
	for _, token := range want {
		if set[token] {
			score++
		}
	}
	return score
}

func defaultString(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

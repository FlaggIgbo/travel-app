package flightclaw

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"travel-app/internal/telemetry"
	"travel-app/internal/traveldata"
)

// SearchParams defines arguments passed to FlightClaw's search_flights MCP tool.
type SearchParams struct {
	Origin         string
	Destination    string
	DepartureDate  string
	ReturnDate     string
	CabinClass     string
	Adults         int
	MaxConnections *int
}

// FlightLeg represents a single directional leg (slice) of a flight offer, such as outbound or return.
type FlightLeg struct {
	Airline         string   `json:"airline,omitempty"`
	AirlineCode     string   `json:"airlineCode,omitempty"`
	FlightNumber    string   `json:"flightNumber,omitempty"`
	Origin          string   `json:"origin"`
	OriginCity      string   `json:"originCity,omitempty"`
	Destination     string   `json:"destination"`
	DestinationCity string   `json:"destinationCity,omitempty"`
	DepartureDate   string   `json:"departureDate,omitempty"`
	DepartureTime   string   `json:"departureTime"`
	ArrivalDate     string   `json:"arrivalDate,omitempty"`
	ArrivalTime     string   `json:"arrivalTime"`
	Duration        string   `json:"duration"`
	Stops           int      `json:"stops"`
	StopAirports    []string `json:"stopAirports,omitempty"`
}

// FlightOffer is a normalized flight result parsed from FlightClaw's search_flights tool output.
type FlightOffer struct {
	ID              string
	Airline         string
	AirlineCode     string
	FlightNumber    string
	Origin          string
	OriginCity      string
	Destination     string
	DestinationCity string
	DepartureDate   string
	DepartureTime   string
	ArrivalDate     string
	ArrivalTime     string
	Duration        string
	Stops           int
	StopAirports    []string
	Price           float64
	Currency        string
	CabinClass      string
	BookingLink     string
	Notes           string
	Legs            []FlightLeg
}

// CheckoutPassenger describes an inline traveler passed to FlightClaw's create_checkout tool.
type CheckoutPassenger struct {
	GivenName   string `json:"given_name"`
	FamilyName  string `json:"family_name"`
	BornOn      string `json:"born_on"`
	Gender      string `json:"gender,omitempty"`
	Title       string `json:"title,omitempty"`
	Nationality string `json:"nationality,omitempty"`
	Email       string `json:"email"`
	PhoneNumber string `json:"phone_number"`
}

// ToolError is returned when a FlightClaw MCP tool responds with isError: true.
type ToolError struct {
	Tool    string
	Message string
}

func (e *ToolError) Error() string {
	return e.Message
}

// CheckoutParams defines arguments passed to FlightClaw's create_checkout MCP tool.
type CheckoutParams struct {
	OfferID        string
	Passengers     []CheckoutPassenger
	SavedTravelers []string
}

// CheckoutResult holds the hosted FlightClaw checkout URL and fare total.
type CheckoutResult struct {
	CheckoutURL   string  `json:"checkoutUrl"`
	CheckoutID    string  `json:"checkoutId,omitempty"`
	TotalAmount   float64 `json:"totalAmount,omitempty"`
	TotalCurrency string  `json:"totalCurrency,omitempty"`
}

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type mcpToolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
}

// CheckConnection verifies that the FlightClaw MCP endpoint is reachable and accepts
// the bearer token by running only the MCP initialize handshake with a short timeout.
func (c *Client) CheckConnection(ctx context.Context, accessToken string) error {
	if strings.TrimSpace(accessToken) == "" {
		return ErrUnauthorized
	}

	probeCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		probeCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}

	initReq := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "initialize",
		Params: map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo": map[string]string{
				"name":    "travel-app",
				"version": "1.0.0",
			},
		},
	}
	rpcResp, _, err := c.doMCPRequest(probeCtx, accessToken, "", initReq)
	if err != nil {
		return err
	}
	if rpcResp != nil && rpcResp.Error != nil {
		return fmt.Errorf("FlightClaw initialize error (%d): %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return nil
}

// callMCPTool performs a Streamable HTTP MCP session (initialize -> notifications/initialized -> tools/call)
// against FlightClaw using the caller's OAuth 2.1 access token.
func (c *Client) callMCPTool(ctx context.Context, accessToken, toolName string, args map[string]any, logFields map[string]any) (*mcpToolCallResult, time.Duration, error) {
	if strings.TrimSpace(accessToken) == "" {
		return nil, 0, ErrUnauthorized
	}

	start := time.Now()
	initReq := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "initialize",
		Params: map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo": map[string]string{
				"name":    "travel-app",
				"version": "1.0.0",
			},
		},
	}
	_, sessionID, err := c.doMCPRequest(ctx, accessToken, "", initReq)
	if err != nil {
		elapsed := time.Since(start)
		fields := cloneLogFields(logFields)
		fields["tool"] = toolName
		fields["duration_ms"] = float64(elapsed.Microseconds()) / 1000.0
		fields["error"] = err.Error()
		// Unauthorized tokens and caller timeouts are expected in fan-out searches;
		// log them as warnings here so they don't spam error alerts.
		level := "error"
		if errors.Is(err, ErrUnauthorized) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			level = "warn"
		}
		log.Printf("flightclaw: initialize (%s) failed after %s: %v", toolName, elapsed.Round(time.Millisecond), err)
		telemetry.Log(level, "flightclaw.initialize_failed", fields)
		return nil, elapsed, fmt.Errorf("MCP initialize failed: %w", err)
	}

	// Send notifications/initialized (best-effort; short timeout so it cannot stall tool calls).
	notifCtx, notifCancel := context.WithTimeout(ctx, 2*time.Second)
	_ = c.doMCPNotification(notifCtx, accessToken, sessionID, jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  "notifications/initialized",
	})
	notifCancel()

	callReq := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	}
	rpcResp, _, err := c.doMCPRequest(ctx, accessToken, sessionID, callReq)
	if err != nil {
		elapsed := time.Since(start)
		fields := cloneLogFields(logFields)
		fields["tool"] = toolName
		fields["duration_ms"] = float64(elapsed.Microseconds()) / 1000.0
		fields["error"] = err.Error()
		log.Printf("flightclaw: %s failed after %s: %v", toolName, elapsed.Round(time.Millisecond), err)
		telemetry.Log("error", "flightclaw."+toolName+"_failed", fields)
		return nil, elapsed, fmt.Errorf("MCP %s failed: %w", toolName, err)
	}
	if rpcResp.Error != nil {
		elapsed := time.Since(start)
		fields := cloneLogFields(logFields)
		fields["tool"] = toolName
		fields["code"] = rpcResp.Error.Code
		fields["duration_ms"] = float64(elapsed.Microseconds()) / 1000.0
		fields["error"] = rpcResp.Error.Message
		log.Printf("flightclaw: %s tool error (%d) after %s: %s", toolName, rpcResp.Error.Code, elapsed.Round(time.Millisecond), rpcResp.Error.Message)
		telemetry.Log("error", "flightclaw.tool_error", fields)
		return nil, elapsed, fmt.Errorf("FlightClaw tool error (%d): %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	var toolResult mcpToolCallResult
	if err := json.Unmarshal(rpcResp.Result, &toolResult); err != nil {
		return nil, time.Since(start), fmt.Errorf("failed to decode FlightClaw tool result: %w", err)
	}
	if toolResult.IsError {
		msg := collectTextContent(&toolResult)
		if msg == "" {
			msg = fmt.Sprintf("FlightClaw returned an error for %s", toolName)
		}
		return nil, time.Since(start), &ToolError{Tool: toolName, Message: msg}
	}
	return &toolResult, time.Since(start), nil
}

func cloneLogFields(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+4)
	for k, v := range in {
		out[k] = v
	}
	return out
}

// SearchFlights performs a Streamable HTTP MCP session (initialize -> tools/call search_flights)
// against FlightClaw using the caller's OAuth 2.1 access token.
func (c *Client) SearchFlights(ctx context.Context, accessToken string, params SearchParams) ([]FlightOffer, error) {
	args := map[string]any{
		"origin":      strings.ToUpper(strings.TrimSpace(params.Origin)),
		"destination": strings.ToUpper(strings.TrimSpace(params.Destination)),
		"date":        strings.TrimSpace(params.DepartureDate),
	}
	if ret := strings.TrimSpace(params.ReturnDate); ret != "" {
		args["return_date"] = ret
	}
	if cabin := mapCabinClass(params.CabinClass); cabin != "" {
		args["cabin"] = cabin
	}
	if params.Adults > 0 {
		args["adults"] = params.Adults
	}
	if params.MaxConnections != nil {
		args["max_connections"] = *params.MaxConnections
	}

	toolResult, elapsed, err := c.callMCPTool(ctx, accessToken, "search_flights", args, map[string]any{
		"origin":      params.Origin,
		"destination": params.Destination,
	})
	if err != nil {
		return nil, err
	}

	offers := parseToolResult(toolResult, params)
	log.Printf("flightclaw: search_flights %s->%s returned %d offer(s) in %s", params.Origin, params.Destination, len(offers), elapsed.Round(time.Millisecond))
	telemetry.Log("info", "flightclaw.search_flights", map[string]any{
		"origin":      params.Origin,
		"destination": params.Destination,
		"offer_count": len(offers),
		"duration_ms": float64(elapsed.Microseconds()) / 1000.0,
	})
	return offers, nil
}

// CreateCheckout calls FlightClaw's create_checkout MCP tool to generate a hosted payment URL
// for a specific flight offer ID.
func (c *Client) CreateCheckout(ctx context.Context, accessToken string, params CheckoutParams) (*CheckoutResult, error) {
	offerID := strings.TrimSpace(params.OfferID)
	if offerID == "" {
		return nil, errors.New("offer_id is required")
	}

	args := map[string]any{
		"offer_id": offerID,
	}
	if len(params.Passengers) > 0 {
		args["passengers"] = params.Passengers
	} else if len(params.SavedTravelers) > 0 {
		args["passengers"] = params.SavedTravelers
	}

	toolResult, elapsed, err := c.callMCPTool(ctx, accessToken, "create_checkout", args, map[string]any{
		"offer_id": offerID,
	})
	if err != nil {
		return nil, err
	}

	checkout, err := parseCheckoutResult(toolResult)
	if err != nil {
		return nil, err
	}
	log.Printf("flightclaw: create_checkout %s succeeded in %s", offerID, elapsed.Round(time.Millisecond))
	telemetry.Log("info", "flightclaw.create_checkout", map[string]any{
		"offer_id":       offerID,
		"checkout_id":    checkout.CheckoutID,
		"total_amount":   checkout.TotalAmount,
		"total_currency": checkout.TotalCurrency,
		"duration_ms":    float64(elapsed.Microseconds()) / 1000.0,
	})
	return checkout, nil
}

func (c *Client) doMCPNotification(ctx context.Context, accessToken, sessionID string, payload jsonRPCRequest) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MCPURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (c *Client) doMCPRequest(ctx context.Context, accessToken, sessionID string, payload jsonRPCRequest) (*jsonRPCResponse, string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MCPURL, bytes.NewReader(raw))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, "", ErrUnauthorized
	}

	newSessionID := resp.Header.Get("Mcp-Session-Id")
	if newSessionID == "" {
		newSessionID = sessionID
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, newSessionID, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newSessionID, fmt.Errorf("MCP HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") {
		rpcResp, err := parseSSEResponse(body)
		return rpcResp, newSessionID, err
	}

	var rpcResp jsonRPCResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return nil, newSessionID, fmt.Errorf("invalid MCP JSON response: %w", err)
	}
	return &rpcResp, newSessionID, nil
}

func parseSSEResponse(body []byte) (*jsonRPCResponse, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var lastResp *jsonRPCResponse
	var dataBuf strings.Builder

	flush := func() {
		if dataBuf.Len() == 0 {
			return
		}
		chunk := strings.TrimSpace(dataBuf.String())
		dataBuf.Reset()
		if chunk == "" || chunk == "[DONE]" {
			return
		}
		var candidate jsonRPCResponse
		if err := json.Unmarshal([]byte(chunk), &candidate); err == nil {
			if len(candidate.Result) > 0 || candidate.Error != nil {
				cp := candidate
				lastResp = &cp
			}
		}
	}

	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	flush()

	if lastResp == nil {
		return nil, errors.New("no JSON-RPC payload found in SSE stream")
	}
	return lastResp, nil
}

func mapCabinClass(cabin string) string {
	switch strings.ToLower(strings.TrimSpace(cabin)) {
	case "premium economy", "premium_economy", "premium":
		return "PREMIUM_ECONOMY"
	case "business":
		return "BUSINESS"
	case "first", "first class":
		return "FIRST"
	case "economy", "":
		return "ECONOMY"
	default:
		return "ECONOMY"
	}
}

func displayCabinClass(cabin string) string {
	switch strings.ToLower(strings.TrimSpace(cabin)) {
	case "premium_economy", "premium economy", "premium":
		return "Premium Economy"
	case "business":
		return "Business"
	case "first", "first class":
		return "First"
	default:
		return "Economy"
	}
}

func collectTextContent(res *mcpToolCallResult) string {
	var parts []string
	for _, c := range res.Content {
		if strings.TrimSpace(c.Text) != "" {
			parts = append(parts, strings.TrimSpace(c.Text))
		}
	}
	return strings.Join(parts, "\n")
}

func parseToolResult(res *mcpToolCallResult, params SearchParams) []FlightOffer {
	// 1. Try structuredContent first.
	if len(res.StructuredContent) > 0 {
		if offers := parseOffersJSON(res.StructuredContent, params); len(offers) > 0 {
			return offers
		}
	}
	// 2. Try parsing JSON inside content[].text.
	for _, block := range res.Content {
		text := strings.TrimSpace(block.Text)
		if text == "" {
			continue
		}
		if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
			if offers := parseOffersJSON([]byte(text), params); len(offers) > 0 {
				return offers
			}
		}
	}
	// 3. Fallback: parse human-readable FlightClaw text output if returned as prose/markdown.
	combined := collectTextContent(res)
	if combined != "" {
		return parseOffersFromText(combined, params)
	}
	return nil
}

func parseOffersJSON(raw []byte, params SearchParams) []FlightOffer {
	var top any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}

	var items []any
	var defaultCurrency string
	switch v := top.(type) {
	case []any:
		items = v
	case map[string]any:
		defaultCurrency = firstString(v, "currency", "total_currency")
		for _, key := range []string{"offers", "flights", "results", "data", "itineraries"} {
			if arr, ok := v[key].([]any); ok {
				items = arr
				break
			}
		}
	}
	if len(items) == 0 {
		return nil
	}

	originCity := resolveCity(params.Origin)
	destCity := resolveCity(params.Destination)
	cabin := displayCabinClass(params.CabinClass)

	offers := make([]FlightOffer, 0, len(items))
	loggedSchema := false
	for i, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		offer, hasMeaningfulData, missingCore := normalizeOfferMap(m, i, params, originCity, destCity, cabin, defaultCurrency)
		if missingCore && !loggedSchema {
			keys := sortedMapKeys(m)
			log.Printf("flightclaw: offer %q missing core fields (airline=%q dep=%q arr=%q stops=%d price=%.2f); raw keys=%v",
				offer.ID, offer.Airline, offer.DepartureTime, offer.ArrivalTime, offer.Stops, offer.Price, keys)
			telemetry.Log("warn", "flightclaw.schema_missing", map[string]any{
				"offer_id": offer.ID,
				"airline":  offer.Airline,
				"stops":    offer.Stops,
				"price":    offer.Price,
				"raw_keys": keys,
			})
			loggedSchema = true
		}
		if hasMeaningfulData {
			offers = append(offers, offer)
		}
	}

	sort.SliceStable(offers, func(i, j int) bool {
		if offers[i].Price == 0 {
			return false
		}
		if offers[j].Price == 0 {
			return true
		}
		return offers[i].Price < offers[j].Price
	})
	return offers
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

type legSeed struct {
	airline      string
	airlineCode  string
	flightNum    string
	origin       string
	dest         string
	depRaw       string
	arrRaw       string
	duration     string
	stops        int
	hasStops     bool
	stopAirports []string
	extraSegs    []any
	fallbackOrig string
	fallbackDest string
	fallbackDate string
}

func extractLegMaps(m map[string]any) []map[string]any {
	if slices, ok := m["slices"].([]any); ok && len(slices) > 0 {
		return collectMapItems(slices)
	}
	if outbound, ok := m["outbound"].(map[string]any); ok {
		legs := []map[string]any{outbound}
		for _, rk := range []string{"inbound", "return", "return_leg", "return_slice"} {
			if retLeg, ok := m[rk].(map[string]any); ok {
				legs = append(legs, retLeg)
				break
			}
		}
		return legs
	}
	for _, lk := range []string{"legs", "itineraries", "flights"} {
		if arr, ok := m[lk].([]any); ok && len(arr) > 0 {
			if collected := collectMapItems(arr); len(collected) > 0 {
				return collected
			}
		}
	}
	return nil
}

func collectMapItems(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if lm, ok := item.(map[string]any); ok && lm != nil {
			out = append(out, lm)
		}
	}
	return out
}

func parseOfferLeg(legMap map[string]any, seed legSeed) (FlightLeg, bool) {
	origin := seed.origin
	dest := seed.dest
	depRaw := seed.depRaw
	arrRaw := seed.arrRaw
	duration := seed.duration
	flightNum := seed.flightNum
	stops := seed.stops
	hasStops := seed.hasStops
	stopAirports := append([]string(nil), seed.stopAirports...)

	var legAirline, legCode string
	var segs []any
	if legMap != nil {
		if duration == "" {
			duration = formatISODuration(firstString(legMap, "duration", "total_duration", "duration_text"))
		}
		if duration == "" {
			if mins := firstInt(legMap, "duration_minutes", "total_duration_minutes"); mins > 0 {
				duration = formatMinutesDuration(mins)
			}
		}
		if origin == "" {
			origin = extractAirportCode(legMap, "origin", "origin_iata", "origin_airport", "departure_airport", "from")
		}
		if dest == "" {
			dest = extractAirportCode(legMap, "destination", "destination_iata", "destination_airport", "arrival_airport", "to")
		}
		if depRaw == "" {
			depRaw = firstString(legMap, "departure_time", "departing_at", "departure_at", "departure_datetime", "departs_at", "dep_time", "departure")
		}
		if arrRaw == "" {
			arrRaw = firstString(legMap, "arrival_time", "arriving_at", "arrival_at", "arrival_datetime", "arrives_at", "arr_time", "arrival")
		}
		legAirline, legCode = extractCarrier(legMap)
		if flightNum == "" {
			flightNum = firstString(legMap, "flight_number", "flightNumber", "flight_no")
		}
		if !hasStops {
			stops, hasStops = extractStops(legMap)
		}
		if len(stopAirports) == 0 {
			if sa, ok := legMap["stop_airports"].([]any); ok {
				for _, v := range sa {
					if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
						stopAirports = append(stopAirports, strings.ToUpper(strings.TrimSpace(s)))
					}
				}
			}
		}
		if s, ok := legMap["segments"].([]any); ok && len(s) > 0 {
			segs = s
		}
	}
	if len(segs) > 0 {
		applySegments(segs, &origin, &dest, &depRaw, &arrRaw, &legAirline, &legCode, &flightNum, &stops, &hasStops, &stopAirports)
	}
	if len(seed.extraSegs) > 0 {
		applySegments(seed.extraSegs, &origin, &dest, &depRaw, &arrRaw, &legAirline, &legCode, &flightNum, &stops, &hasStops, &stopAirports)
	}

	if legAirline == "" {
		legAirline = seed.airline
	}
	if legCode == "" {
		legCode = seed.airlineCode
	}
	if !hasStops {
		if len(stopAirports) > 0 {
			stops = len(stopAirports)
			hasStops = true
		} else {
			stops = -1 // unknown
		}
	}
	if legCode == "" && flightNum != "" {
		if cm := reFlightCarrierPrefix.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(flightNum))); len(cm) == 2 {
			legCode = cm[1]
		}
	}
	if flightNum != "" && legCode != "" && reDigitsOnly.MatchString(strings.TrimSpace(flightNum)) {
		flightNum = strings.ToUpper(legCode) + " " + strings.TrimSpace(flightNum)
	}

	depDate := extractDatePrefix(depRaw)
	if depDate == "" {
		depDate = strings.TrimSpace(seed.fallbackDate)
	}
	arrDate := extractDatePrefix(arrRaw)
	depTime := formatClockTime(depRaw)
	arrTime := formatClockTime(arrRaw)

	if origin == "" {
		origin = strings.ToUpper(strings.TrimSpace(seed.fallbackOrig))
	}
	if dest == "" {
		dest = strings.ToUpper(strings.TrimSpace(seed.fallbackDest))
	}
	originCity := resolveCity(origin)
	destCity := resolveCity(dest)

	if legAirline == "" {
		legAirline = legCode
	}
	if legAirline == "" {
		legAirline = "Airline"
	}
	if flightNum == "" && legCode != "" {
		flightNum = legCode
	}
	duration = formatISODuration(duration)
	if duration == "" {
		duration = "—"
	}

	return FlightLeg{
		Airline:         legAirline,
		AirlineCode:     strings.ToUpper(legCode),
		FlightNumber:    flightNum,
		Origin:          strings.ToUpper(origin),
		OriginCity:      originCity,
		Destination:     strings.ToUpper(dest),
		DestinationCity: destCity,
		DepartureDate:   depDate,
		DepartureTime:   depTime,
		ArrivalDate:     arrDate,
		ArrivalTime:     arrTime,
		Duration:        duration,
		Stops:           stops,
		StopAirports:    stopAirports,
	}, hasStops
}

func normalizeOfferMap(m map[string]any, idx int, params SearchParams, defaultOriginCity, defaultDestCity, defaultCabin, defaultCurrency string) (FlightOffer, bool, bool) {
	id := firstString(m, "offer_id", "id")
	if id == "" {
		id = fmt.Sprintf("fc-%d", idx+1)
	}

	price := firstFloat(m, "total_amount", "price", "amount", "fare_amount", "total_price", "price_amount", "unit_amount")
	currency := firstString(m, "total_currency", "currency")
	// Support nested price/fare/total objects (e.g. {"price": {"amount": 178.5, "currency": "GBP"}}).
	for _, pk := range []string{"price", "fare", "total", "pricing"} {
		if po, ok := m[pk].(map[string]any); ok {
			if price == 0 {
				price = firstFloat(po, "total_amount", "amount", "total", "value", "price", "fare_amount")
			}
			if currency == "" {
				currency = firstString(po, "currency", "total_currency", "code")
			}
		}
	}
	if currency == "" {
		currency = defaultCurrency
	}
	if currency == "" {
		currency = "USD"
	}

	airline, airlineCode := extractCarrier(m)
	flightNum := firstString(m, "flight_number", "flightNumber", "flight_no")
	origin := extractAirportCode(m, "origin", "origin_iata", "origin_airport", "departure_airport", "from")
	dest := extractAirportCode(m, "destination", "destination_iata", "destination_airport", "arrival_airport", "to")
	depTime := firstString(m, "departure_time", "departing_at", "departure_at", "departure_datetime", "departs_at", "dep_time", "departure")
	arrTime := firstString(m, "arrival_time", "arriving_at", "arrival_at", "arrival_datetime", "arrives_at", "arr_time", "arrival")
	duration := firstString(m, "duration", "total_duration", "duration_text")
	if duration == "" {
		if mins := firstInt(m, "duration_minutes", "total_duration_minutes"); mins > 0 {
			duration = formatMinutesDuration(mins)
		}
	}

	stops, hasStops := extractStops(m)
	var stopAirports []string
	if sa, ok := m["stop_airports"].([]any); ok {
		for _, v := range sa {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				stopAirports = append(stopAirports, strings.ToUpper(strings.TrimSpace(s)))
			}
		}
	}
	topSegs, _ := m["segments"].([]any)

	rawLegs := extractLegMaps(m)
	var legs []FlightLeg
	var primaryHasStops bool

	if len(rawLegs) > 0 {
		legs = make([]FlightLeg, 0, len(rawLegs))
		for legIdx, legMap := range rawLegs {
			seed := legSeed{
				airline:     airline,
				airlineCode: airlineCode,
			}
			if legIdx == 0 {
				seed.flightNum = flightNum
				seed.origin = origin
				seed.dest = dest
				seed.depRaw = depTime
				seed.arrRaw = arrTime
				seed.duration = duration
				seed.stops = stops
				seed.hasStops = hasStops
				seed.stopAirports = stopAirports
				seed.extraSegs = topSegs
				seed.fallbackOrig = params.Origin
				seed.fallbackDest = params.Destination
				seed.fallbackDate = params.DepartureDate
			} else if legIdx == 1 {
				seed.fallbackOrig = params.Destination
				seed.fallbackDest = params.Origin
				seed.fallbackDate = params.ReturnDate
			}
			parsedLeg, legHasStops := parseOfferLeg(legMap, seed)
			if legIdx == 0 {
				primaryHasStops = legHasStops
			}
			legs = append(legs, parsedLeg)
		}
	} else {
		firstLeg, legHasStops := parseOfferLeg(nil, legSeed{
			airline:      airline,
			airlineCode:  airlineCode,
			flightNum:    flightNum,
			origin:       origin,
			dest:         dest,
			depRaw:       depTime,
			arrRaw:       arrTime,
			duration:     duration,
			stops:        stops,
			hasStops:     hasStops,
			stopAirports: stopAirports,
			extraSegs:    topSegs,
			fallbackOrig: params.Origin,
			fallbackDest: params.Destination,
			fallbackDate: params.DepartureDate,
		})
		primaryHasStops = legHasStops
		legs = []FlightLeg{firstLeg}
	}

	primary := legs[0]
	originCity := primary.OriginCity
	if originCity == "" {
		originCity = defaultOriginCity
	}
	destCity := primary.DestinationCity
	if destCity == "" {
		destCity = defaultDestCity
	}
	topDuration := formatISODuration(duration)
	if topDuration == "" {
		topDuration = primary.Duration
	}

	hasMeaningfulData := price > 0 || airline != "" || airlineCode != "" || primary.Airline != "Airline" || primary.AirlineCode != "" || primary.DepartureTime != ""
	missingCore := price == 0 || (primary.Airline == "Airline" && primary.AirlineCode == "") || primary.DepartureTime == "" || !primaryHasStops

	cabin := firstString(m, "cabin", "cabin_class")
	if cabin == "" {
		cabin = defaultCabin
	} else {
		cabin = displayCabinClass(cabin)
	}

	bookingLink := firstString(m, "checkout_url", "booking_url", "booking_link", "url")

	return FlightOffer{
		ID:              id,
		Airline:         primary.Airline,
		AirlineCode:     primary.AirlineCode,
		FlightNumber:    primary.FlightNumber,
		Origin:          primary.Origin,
		OriginCity:      originCity,
		Destination:     primary.Destination,
		DestinationCity: destCity,
		DepartureDate:   primary.DepartureDate,
		DepartureTime:   primary.DepartureTime,
		ArrivalDate:     primary.ArrivalDate,
		ArrivalTime:     primary.ArrivalTime,
		Duration:        topDuration,
		Stops:           primary.Stops,
		StopAirports:    primary.StopAirports,
		Price:           price,
		Currency:        strings.ToUpper(currency),
		CabinClass:      cabin,
		BookingLink:     bookingLink,
		Legs:            legs,
	}, hasMeaningfulData, missingCore
}

var (
	reFlightCarrierPrefix = regexp.MustCompile(`^([A-Z0-9]{2})\s*\d+`)
	reDigitsOnly          = regexp.MustCompile(`^\d+$`)
	reISODatePrefix       = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})`)
)

func extractDatePrefix(raw string) string {
	raw = strings.TrimSpace(raw)
	if m := reISODatePrefix.FindStringSubmatch(raw); len(m) == 2 {
		return m[1]
	}
	return ""
}

func applySegments(segs []any, origin, dest, depTime, arrTime, airline, airlineCode, flightNum *string, stops *int, hasStops *bool, stopAirports *[]string) {
	if !*hasStops {
		*stops = len(segs) - 1
		*hasStops = true
	}
	if firstSeg, ok := segs[0].(map[string]any); ok {
		if *depTime == "" {
			*depTime = firstString(firstSeg, "departing_at", "departure_time", "departure_at", "departs_at", "dep_time", "departure")
		}
		if *origin == "" {
			*origin = extractAirportCode(firstSeg, "origin", "origin_iata", "origin_airport", "departure_airport", "from")
		}
		if *airline == "" || *airlineCode == "" {
			segAirline, segCode := extractCarrier(firstSeg)
			if *airline == "" {
				*airline = segAirline
			}
			if *airlineCode == "" {
				*airlineCode = segCode
			}
		}
		if *flightNum == "" {
			if fn := firstString(firstSeg, "marketing_carrier_flight_number", "operating_carrier_flight_number", "flight_number", "flightNumber", "number"); fn != "" {
				if *airlineCode != "" && !strings.HasPrefix(strings.ToUpper(fn), strings.ToUpper(*airlineCode)) {
					*flightNum = strings.ToUpper(*airlineCode) + " " + fn
				} else {
					*flightNum = fn
				}
			}
		}
	}
	if lastSeg, ok := segs[len(segs)-1].(map[string]any); ok {
		if *arrTime == "" {
			*arrTime = firstString(lastSeg, "arriving_at", "arrival_time", "arrival_at", "arrives_at", "arr_time", "arrival")
		}
		if *dest == "" {
			*dest = extractAirportCode(lastSeg, "destination", "destination_iata", "destination_airport", "arrival_airport", "to")
		}
	}
	if len(*stopAirports) == 0 {
		for sIdx := 0; sIdx < len(segs)-1; sIdx++ {
			if seg, ok := segs[sIdx].(map[string]any); ok {
				if code := extractAirportCode(seg, "destination", "destination_iata", "destination_airport", "arrival_airport", "to"); code != "" {
					*stopAirports = append(*stopAirports, code)
				}
			}
		}
	}
}

func extractCarrier(m map[string]any) (string, string) {
	name := firstString(m, "airline", "carrier", "airline_name", "carrier_name", "validating_airline")
	code := firstString(m, "airline_code", "carrier_code", "iata_code", "validating_carrier_code")

	for _, ck := range []string{"owner", "marketing_carrier", "operating_carrier", "validating_carrier", "airline", "carrier"} {
		if obj, ok := m[ck].(map[string]any); ok {
			if name == "" {
				name = firstString(obj, "name", "airline_name", "label")
			}
			if code == "" {
				code = firstString(obj, "iata_code", "code", "iata")
			}
		}
	}
	if name == "" || code == "" {
		for _, ak := range []string{"airlines", "carriers"} {
			if arr, ok := m[ak].([]any); ok && len(arr) > 0 {
				switch first := arr[0].(type) {
				case string:
					s := strings.TrimSpace(first)
					if len(s) == 2 && code == "" {
						code = strings.ToUpper(s)
					} else if name == "" {
						name = s
					}
				case map[string]any:
					if name == "" {
						name = firstString(first, "name", "airline_name", "label")
					}
					if code == "" {
						code = firstString(first, "iata_code", "code", "iata")
					}
				}
			}
		}
	}
	// If the string stored in "airline"/"carrier" is actually a 2-letter IATA code, treat it as code too.
	if code == "" && len(name) == 2 && strings.ToUpper(name) == name {
		code = name
	}
	return name, strings.ToUpper(code)
}

func extractAirportCode(m map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			if s := strings.TrimSpace(t); s != "" {
				return strings.ToUpper(s)
			}
		case map[string]any:
			if s := firstString(t, "iata_code", "code", "airport", "iata"); s != "" {
				return strings.ToUpper(s)
			}
		}
	}
	return ""
}

func extractStops(m map[string]any) (int, bool) {
	for _, k := range []string{"stops", "connections", "num_stops", "stop_count", "number_of_stops"} {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			return int(t), true
		case int:
			return t, true
		case json.Number:
			if i, err := t.Int64(); err == nil {
				return int(i), true
			}
		case string:
			s := strings.ToLower(strings.TrimSpace(t))
			if s == "" {
				continue
			}
			if s == "nonstop" || s == "non-stop" || s == "direct" {
				return 0, true
			}
			if i, err := strconv.Atoi(s); err == nil {
				return i, true
			}
			if sm := reStops.FindStringSubmatch(s); len(sm) == 2 {
				if i, err := strconv.Atoi(sm[1]); err == nil {
					return i, true
				}
			}
		case []any:
			return len(t), true
		}
	}
	if layovers, ok := m["layovers"].([]any); ok {
		return len(layovers), true
	}
	return 0, false
}

func formatMinutesDuration(mins int) string {
	if mins <= 0 {
		return ""
	}
	h := mins / 60
	m := mins % 60
	if h > 0 && m > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if h > 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dm", m)
}

var (
	rePrice    = regexp.MustCompile(`\$([0-9]+(?:\.[0-9]{1,2})?)`)
	reTimePair = regexp.MustCompile(`(\d{1,2}:\d{2}(?:\s*[AP]M)?)\s*(?:->|→|-|–)\s*(\d{1,2}:\d{2}(?:\s*[AP]M)?)`)
	reDuration = regexp.MustCompile(`(\d+h\s*\d*m?)`)
	reOfferID  = regexp.MustCompile(`off_[A-Za-z0-9]+`)
	reStops    = regexp.MustCompile(`(?i)(\d+)\s*stop`)
)

func parseOffersFromText(text string, params SearchParams) []FlightOffer {
	lines := strings.Split(text, "\n")
	origin := strings.ToUpper(strings.TrimSpace(params.Origin))
	dest := strings.ToUpper(strings.TrimSpace(params.Destination))
	originCity := resolveCity(origin)
	destCity := resolveCity(dest)
	cabin := displayCabinClass(params.CabinClass)

	var offers []FlightOffer
	for _, line := range lines {
		priceMatch := rePrice.FindStringSubmatch(line)
		if len(priceMatch) < 2 {
			continue
		}
		price, err := strconv.ParseFloat(priceMatch[1], 64)
		if err != nil || price <= 0 {
			continue
		}

		id := reOfferID.FindString(line)
		if id == "" {
			id = fmt.Sprintf("fc-txt-%d", len(offers)+1)
		}

		depTime, arrTime := "", ""
		if tm := reTimePair.FindStringSubmatch(line); len(tm) == 3 {
			depTime = strings.TrimSpace(tm[1])
			arrTime = strings.TrimSpace(tm[2])
		}
		dur := reDuration.FindString(line)
		if dur == "" {
			dur = "—"
		}
		stops := 0
		if sm := reStops.FindStringSubmatch(line); len(sm) == 2 {
			stops, _ = strconv.Atoi(sm[1])
		}

		// Extract a readable airline label from the start of the line.
		cleanLine := strings.TrimLeft(strings.TrimSpace(line), "-*•0123456789. ")
		airline := cleanLine
		if idx := strings.IndexAny(airline, "|($"); idx > 0 {
			airline = strings.TrimSpace(airline[:idx])
		}
		if len(airline) > 36 {
			airline = strings.TrimSpace(airline[:36])
		}
		if airline == "" {
			airline = "FlightClaw Carrier"
		}

		offers = append(offers, FlightOffer{
			ID:              id,
			Airline:         airline,
			AirlineCode:     strings.ToUpper(airline[:min(2, len(airline))]),
			FlightNumber:    id,
			Origin:          origin,
			OriginCity:      originCity,
			Destination:     dest,
			DestinationCity: destCity,
			DepartureTime:   depTime,
			ArrivalTime:     arrTime,
			Duration:        dur,
			Stops:           stops,
			Price:           price,
			Currency:        "USD",
			CabinClass:      cabin,
			Notes:           strings.TrimSpace(line),
		})
	}
	return offers
}

var reCheckoutURL = regexp.MustCompile(`https?://[^\s<>"'\)\]]+`)

func parseCheckoutResult(res *mcpToolCallResult) (*CheckoutResult, error) {
	if len(res.StructuredContent) > 0 {
		if out, ok := parseCheckoutJSON(res.StructuredContent); ok {
			return out, nil
		}
	}
	for _, block := range res.Content {
		text := strings.TrimSpace(block.Text)
		if text == "" {
			continue
		}
		if strings.HasPrefix(text, "{") {
			if out, ok := parseCheckoutJSON([]byte(text)); ok {
				return out, nil
			}
		}
	}
	combined := collectTextContent(res)
	if match := reCheckoutURL.FindString(combined); match != "" {
		clean := strings.TrimRight(match, ".,;:!?")
		if isHTTPURL(clean) {
			return &CheckoutResult{CheckoutURL: clean}, nil
		}
	}
	return nil, errors.New("FlightClaw create_checkout response did not include a valid checkout URL")
}

func parseCheckoutJSON(raw []byte) (*CheckoutResult, bool) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, false
	}
	for _, nestedKey := range []string{"checkout", "data", "result"} {
		if nested, ok := m[nestedKey].(map[string]any); ok {
			m = nested
			break
		}
	}
	checkoutURL := firstString(m, "checkout_url", "checkoutUrl", "url", "booking_url", "payment_url")
	if !isHTTPURL(checkoutURL) {
		return nil, false
	}
	checkoutID := firstString(m, "checkout_id", "checkoutId", "id")
	totalAmount := firstFloat(m, "total_amount", "totalAmount", "amount", "total", "price")
	totalCurrency := strings.ToUpper(firstString(m, "total_currency", "totalCurrency", "currency"))
	if totalAmount == 0 || totalCurrency == "" {
		for _, pk := range []string{"total", "price", "amount"} {
			if po, ok := m[pk].(map[string]any); ok {
				if totalAmount == 0 {
					totalAmount = firstFloat(po, "total_amount", "amount", "value", "total")
				}
				if totalCurrency == "" {
					totalCurrency = strings.ToUpper(firstString(po, "currency", "total_currency", "code"))
				}
			}
		}
	}
	return &CheckoutResult{
		CheckoutURL:   checkoutURL,
		CheckoutID:    checkoutID,
		TotalAmount:   totalAmount,
		TotalCurrency: totalCurrency,
	}, true
}

func isHTTPURL(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

func resolveCity(iata string) string {
	code := strings.ToUpper(strings.TrimSpace(iata))
	if code == "" {
		return ""
	}
	if ap, ok := traveldata.GetAirport(code); ok && ap.City != "" {
		return ap.City
	}
	return code
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch s := v.(type) {
			case string:
				if strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
		}
	}
	return ""
}

func firstFloat(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch n := v.(type) {
			case float64:
				return n
			case int:
				return float64(n)
			case string:
				if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
					return f
				}
			}
		}
	}
	return 0
}

func firstInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch n := v.(type) {
			case float64:
				return int(n)
			case int:
				return n
			case string:
				if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
					return i
				}
			}
		}
	}
	return 0
}

func formatClockTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.Format("15:04")
		}
	}
	return raw
}

var reISODuration = regexp.MustCompile(`^P(?:(\d+)D)?T?(?:(\d+)H)?(?:(\d+)M)?`)

func formatISODuration(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "P") {
		return raw
	}
	m := reISODuration.FindStringSubmatch(raw)
	if len(m) != 4 {
		return raw
	}
	days, _ := strconv.Atoi(m[1])
	hours, _ := strconv.Atoi(m[2])
	mins, _ := strconv.Atoi(m[3])
	totalHours := days*24 + hours
	if totalHours > 0 && mins > 0 {
		return fmt.Sprintf("%dh %dm", totalHours, mins)
	}
	if totalHours > 0 {
		return fmt.Sprintf("%dh", totalHours)
	}
	if mins > 0 {
		return fmt.Sprintf("%dm", mins)
	}
	return raw
}

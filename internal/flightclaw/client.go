package flightclaw

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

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
	DepartureTime   string
	ArrivalTime     string
	Duration        string
	Stops           int
	StopAirports    []string
	Price           float64
	Currency        string
	CabinClass      string
	BookingLink     string
	Notes           string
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

// SearchFlights performs a Streamable HTTP MCP session (initialize -> tools/call search_flights)
// against FlightClaw using the caller's OAuth 2.1 access token.
func (c *Client) SearchFlights(ctx context.Context, accessToken string, params SearchParams) ([]FlightOffer, error) {
	if strings.TrimSpace(accessToken) == "" {
		return nil, ErrUnauthorized
	}

	// 1. Initialize MCP session.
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
		return nil, fmt.Errorf("MCP initialize failed: %w", err)
	}

	// 2. Send notifications/initialized (best-effort; MCP servers may return 202/204).
	_ = c.doMCPNotification(ctx, accessToken, sessionID, jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  "notifications/initialized",
	})

	// 3. Call search_flights tool.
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

	callReq := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      "search_flights",
			"arguments": args,
		},
	}
	rpcResp, _, err := c.doMCPRequest(ctx, accessToken, sessionID, callReq)
	if err != nil {
		return nil, fmt.Errorf("MCP search_flights failed: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("FlightClaw tool error (%d): %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	var toolResult mcpToolCallResult
	if err := json.Unmarshal(rpcResp.Result, &toolResult); err != nil {
		return nil, fmt.Errorf("failed to decode FlightClaw tool result: %w", err)
	}
	if toolResult.IsError {
		msg := collectTextContent(&toolResult)
		if msg == "" {
			msg = "FlightClaw returned an error for search_flights"
		}
		return nil, errors.New(msg)
	}

	offers := parseToolResult(&toolResult, params)
	return offers, nil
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
		return "premium_economy"
	case "business":
		return "business"
	case "first", "first class":
		return "first"
	case "economy", "":
		return "economy"
	default:
		return "economy"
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
	switch v := top.(type) {
	case []any:
		items = v
	case map[string]any:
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
	for i, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		offer := normalizeOfferMap(m, i, params, originCity, destCity, cabin)
		if offer.Price > 0 || offer.Airline != "" || offer.DepartureTime != "" {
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

func normalizeOfferMap(m map[string]any, idx int, params SearchParams, defaultOriginCity, defaultDestCity, defaultCabin string) FlightOffer {
	id := firstString(m, "offer_id", "id")
	if id == "" {
		id = fmt.Sprintf("fc-%d", idx+1)
	}

	price := firstFloat(m, "total_amount", "price", "amount", "fare_amount")
	currency := firstString(m, "total_currency", "currency")
	if currency == "" {
		currency = "USD"
	}

	airline := firstString(m, "airline", "carrier", "airline_name")
	airlineCode := firstString(m, "airline_code", "carrier_code", "iata_code")
	if owner, ok := m["owner"].(map[string]any); ok {
		if airline == "" {
			airline = firstString(owner, "name")
		}
		if airlineCode == "" {
			airlineCode = firstString(owner, "iata_code")
		}
	}

	flightNum := firstString(m, "flight_number", "flightNumber")
	origin := firstString(m, "origin", "origin_iata")
	dest := firstString(m, "destination", "destination_iata")
	depTime := firstString(m, "departure_time", "departing_at", "departure")
	arrTime := firstString(m, "arrival_time", "arriving_at", "arrival")
	duration := firstString(m, "duration", "total_duration")
	stops := firstInt(m, "stops", "connections")
	var stopAirports []string

	// Support Duffel-style slices -> segments structure.
	if slices, ok := m["slices"].([]any); ok && len(slices) > 0 {
		if firstSlice, ok := slices[0].(map[string]any); ok {
			if duration == "" {
				duration = formatISODuration(firstString(firstSlice, "duration"))
			}
			if origObj, ok := firstSlice["origin"].(map[string]any); ok && origin == "" {
				origin = firstString(origObj, "iata_code")
			}
			if destObj, ok := firstSlice["destination"].(map[string]any); ok && dest == "" {
				dest = firstString(destObj, "iata_code")
			}
			if segs, ok := firstSlice["segments"].([]any); ok && len(segs) > 0 {
				stops = len(segs) - 1
				if firstSeg, ok := segs[0].(map[string]any); ok {
					if depTime == "" {
						depTime = formatClockTime(firstString(firstSeg, "departing_at"))
					}
					if origObj, ok := firstSeg["origin"].(map[string]any); ok && origin == "" {
						origin = firstString(origObj, "iata_code")
					}
					if mc, ok := firstSeg["marketing_carrier"].(map[string]any); ok {
						if airline == "" {
							airline = firstString(mc, "name")
						}
						if airlineCode == "" {
							airlineCode = firstString(mc, "iata_code")
						}
					}
					if fn := firstString(firstSeg, "marketing_carrier_flight_number", "operating_carrier_flight_number"); fn != "" && flightNum == "" {
						if airlineCode != "" {
							flightNum = airlineCode + " " + fn
						} else {
							flightNum = fn
						}
					}
				}
				if lastSeg, ok := segs[len(segs)-1].(map[string]any); ok {
					if arrTime == "" {
						arrTime = formatClockTime(firstString(lastSeg, "arriving_at"))
					}
					if destObj, ok := lastSeg["destination"].(map[string]any); ok && dest == "" {
						dest = firstString(destObj, "iata_code")
					}
				}
				for sIdx := 0; sIdx < len(segs)-1; sIdx++ {
					if seg, ok := segs[sIdx].(map[string]any); ok {
						if destObj, ok := seg["destination"].(map[string]any); ok {
							if code := firstString(destObj, "iata_code"); code != "" {
								stopAirports = append(stopAirports, code)
							}
						}
					}
				}
			}
		}
	}

	if origin == "" {
		origin = strings.ToUpper(strings.TrimSpace(params.Origin))
	}
	if dest == "" {
		dest = strings.ToUpper(strings.TrimSpace(params.Destination))
	}
	originCity := resolveCity(origin)
	if originCity == "" {
		originCity = defaultOriginCity
	}
	destCity := resolveCity(dest)
	if destCity == "" {
		destCity = defaultDestCity
	}

	if airline == "" {
		airline = airlineCode
	}
	if airline == "" {
		airline = "Airline"
	}
	if airlineCode == "" && len(airline) >= 2 {
		airlineCode = strings.ToUpper(airline[:2])
	}
	if flightNum == "" {
		flightNum = airlineCode
	}
	depTime = formatClockTime(depTime)
	arrTime = formatClockTime(arrTime)
	duration = formatISODuration(duration)
	if duration == "" {
		duration = "—"
	}

	cabin := firstString(m, "cabin", "cabin_class")
	if cabin == "" {
		cabin = defaultCabin
	} else {
		cabin = displayCabinClass(cabin)
	}

	bookingLink := firstString(m, "checkout_url", "booking_url", "booking_link")

	return FlightOffer{
		ID:              id,
		Airline:         airline,
		AirlineCode:     strings.ToUpper(airlineCode),
		FlightNumber:    flightNum,
		Origin:          strings.ToUpper(origin),
		OriginCity:      originCity,
		Destination:     strings.ToUpper(dest),
		DestinationCity: destCity,
		DepartureTime:   depTime,
		ArrivalTime:     arrTime,
		Duration:        duration,
		Stops:           stops,
		StopAirports:    stopAirports,
		Price:           price,
		Currency:        strings.ToUpper(currency),
		CabinClass:      cabin,
		BookingLink:     bookingLink,
	}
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

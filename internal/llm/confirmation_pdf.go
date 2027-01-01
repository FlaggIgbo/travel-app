package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
	"travel-app/internal/telemetry"
	"travel-app/internal/traveldata"
)

// ParsedConfirmation holds structured reservation fields extracted from a confirmation PDF.
type ParsedConfirmation struct {
	Type             string  `json:"type"`
	TripType         string  `json:"tripType"`
	ConfirmationCode string  `json:"confirmationCode"`
	Carrier          string  `json:"carrier"`
	VehicleNumber    string  `json:"vehicleNumber"`
	Origin           string  `json:"origin"`
	OriginName       string  `json:"originName"`
	Destination      string  `json:"destination"`
	DestinationName  string  `json:"destinationName"`
	DepartureTime    string  `json:"departureTime"` // "YYYY-MM-DD HH:MM"
	ArrivalTime      string  `json:"arrivalTime"`   // "YYYY-MM-DD HH:MM"
	Seat             string  `json:"seat"`
	CabinClass       string  `json:"cabinClass"`
	BookingClass     string  `json:"bookingClass"`
	PassengerName    string  `json:"passengerName"`
	Price            float64 `json:"price"`
	Currency         string  `json:"currency"`
	Status           string  `json:"status"`
	Notes            string  `json:"notes"`
	ParserEngine     string  `json:"parserEngine"`
}

// confirmationSchema enforces which fields must come back from the LLM gateway.
var confirmationSchema = &JSONSchema{
	Type:        "object",
	Description: "Extracted travel reservation details from confirmation documents",
	Properties: map[string]Property{
		"type":             {Type: "string", Description: "flight|train|bus|hotel|airbnb|homestay", Enum: []string{"flight", "train", "bus", "hotel", "airbnb", "homestay"}},
		"tripType":         {Type: "string", Description: "oneway|roundtrip|multicity"},
		"confirmationCode": {Type: "string", Description: "Confirmation code or record locator"},
		"carrier":          {Type: "string", Description: "Carrier or airline name"},
		"vehicleNumber":    {Type: "string", Description: "Flight number, train number, or vehicle number"},
		"origin":           {Type: "string", Description: "3-letter IATA code if flight, else station/city"},
		"originName":       {Type: "string", Description: "Origin airport or city name"},
		"destination":      {Type: "string", Description: "3-letter IATA code if flight, else station/city"},
		"destinationName":  {Type: "string", Description: "Destination airport or city name"},
		"departureTime":    {Type: "string", Description: "YYYY-MM-DD HH:MM (24-hour local time)"},
		"arrivalTime":      {Type: "string", Description: "YYYY-MM-DD HH:MM (24-hour local time)"},
		"seat":             {Type: "string", Description: "Seat assignment"},
		"cabinClass":       {Type: "string", Description: "Economy|Premium Economy|Business|First"},
		"bookingClass":     {Type: "string", Description: "1-letter fare code like Q, Y, J"},
		"passengerName":    {Type: "string", Description: "Passenger full name"},
		"price":            {Type: "number", Description: "Total reservation price"},
		"currency":         {Type: "string", Description: "Currency code e.g. USD"},
		"status":           {Type: "string", Description: "confirmed|cancelled|pending"},
		"notes":            {Type: "string", Description: "Ticket number or notes"},
	},
	Required: []string{
		"type",
		"confirmationCode",
		"carrier",
		"origin",
		"destination",
	},
}

const (
	confirmationPDFParseBudget    = 45 * time.Second
	confirmationPDFAttemptTimeout = 20 * time.Second
)

// ParseConfirmationPDF extracts travel booking details from a PDF confirmation using the LLM gateway.
// Fallback order:
//   - Production: Gemini multimodal (PDF bytes) -> Ollama Cloud (PDF text) -> Pure-Go deterministic parser
//   - Non-production: Ollama (Cloud or local) -> Pure-Go deterministic parser
func ParseConfirmationPDF(ctx context.Context, pdfBytes []byte, filename string) (*ParsedConfirmation, error) {
	if len(pdfBytes) == 0 {
		return nil, errors.New("empty PDF payload")
	}

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, confirmationPDFParseBudget)
		defer cancel()
	}

	extractedText := ExtractPDFText(pdfBytes)

	gw := GatewayFromContext(ctx)
	req := GatewayRequest{
		SystemPrompt: confirmationSystemPrompt,
		Prompt:       extractedText,
		PDFData:      pdfBytes,
		Schema:       confirmationSchema,
		Timeout:      confirmationPDFAttemptTimeout,
	}

	resp, err := gw.Execute(ctx, req)
	if err == nil && resp != nil && len(resp.RawJSON) > 0 {
		var out ParsedConfirmation
		if unmarshalErr := json.Unmarshal(resp.RawJSON, &out); unmarshalErr == nil {
			normalizeParsedConfirmation(&out)
			out.ParserEngine = resp.Engine
			telemetry.Log("info", "confirmation_pdf.parsed", map[string]any{
				"provider":      resp.Provider,
				"parser_engine": out.ParserEngine,
			})
			return &out, nil
		}
	}

	if err != nil {
		log.Printf("confirmation_pdf: gateway failed for %q, falling back: %v", filename, err)
		telemetry.Log("error", "confirmation_pdf.llm_fallback", map[string]any{
			"error": err.Error(),
		})
	}

	parsed := parseConfirmationFromText(extractedText, filename)
	normalizeParsedConfirmation(parsed)
	parsed.ParserEngine = "builtin-pdf-parser"
	telemetry.Log("warn", "confirmation_pdf.parsed", map[string]any{
		"provider":      "builtin",
		"parser_engine": parsed.ParserEngine,
	})
	return parsed, nil
}

const confirmationSystemPrompt = `You extract structured travel reservation details from confirmation documents (flight, train, bus, hotel, airbnb, homestay).
Return ONLY a valid JSON object with these exact keys (use empty string "" or 0 if unknown):
{
  "type": "flight|train|bus|hotel|airbnb|homestay",
  "tripType": "oneway|roundtrip|multicity",
  "confirmationCode": "",
  "carrier": "",
  "vehicleNumber": "",
  "origin": "3-letter IATA code if flight, else station/city",
  "originName": "",
  "destination": "3-letter IATA code if flight, else station/city",
  "destinationName": "",
  "departureTime": "YYYY-MM-DD HH:MM (24-hour local time)",
  "arrivalTime": "YYYY-MM-DD HH:MM (24-hour local time)",
  "seat": "",
  "cabinClass": "Economy|Premium Economy|Business|First",
  "bookingClass": "1-letter fare code like Q, Y, J if shown",
  "passengerName": "",
  "price": 0,
  "currency": "USD",
  "status": "confirmed",
  "notes": "ticket number or baggage summary"
}`

func resolveGeminiModel() string {
	model := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	if model == "" {
		model = "gemini-3.5-flash-lite"
	}
	return model
}

var geminiAPIBaseURL = "https://generativelanguage.googleapis.com/v1beta/models"

type ollamaConfig struct {
	baseURL string
	apiKey  string
	model   string
}

func resolveOllamaConfig() ollamaConfig {
	apiKey := strings.TrimSpace(os.Getenv("OLLAMA_API_KEY"))
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("OLLAMA_BASE_URL")), "/")
	model := strings.TrimSpace(os.Getenv("OLLAMA_MODEL"))

	if apiKey != "" {
		if baseURL == "" {
			baseURL = "https://ollama.com"
		}
		if model == "" {
			model = "gemma4:31b"
		}
	} else {
		if baseURL == "" {
			baseURL = "http://localhost:11434"
		}
		if model == "" {
			model = "lfm3"
		}
	}

	return ollamaConfig{
		baseURL: baseURL,
		apiKey:  apiKey,
		model:   model,
	}
}

func stripJSONFences(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	return strings.TrimSpace(s)
}

func normalizeParsedConfirmation(p *ParsedConfirmation) {
	if p == nil {
		return
	}

	// Normalize booking type and fall back to "flight" when empty.
	p.Type = strings.ToLower(strings.TrimSpace(p.Type))
	if p.Type == "" || p.Type == "plane" {
		p.Type = "flight"
	}

	// Normalize trip type so small casing differences don't break downstream logic.
	switch strings.ToLower(strings.TrimSpace(p.TripType)) {
	case "roundtrip", "round-trip", "round trip":
		p.TripType = "roundtrip"
	case "multicity", "multi-city", "multi city":
		p.TripType = "multicity"
	default:
		p.TripType = "oneway"
	}

	if p.Currency == "" {
		p.Currency = "USD"
	}

	// Normalize status to one of confirmed, cancelled, or pending.
	switch strings.ToLower(strings.TrimSpace(p.Status)) {
	case "cancelled", "canceled":
		p.Status = "cancelled"
	case "pending":
		p.Status = "pending"
	default:
		p.Status = "confirmed"
	}

	// Normalize common airline cabin labels (e.g. "Basic Economy", "Main Cabin") into our 4 tiers.
	switch strings.ToLower(strings.TrimSpace(p.CabinClass)) {
	case "first", "first class":
		p.CabinClass = "First"
	case "business", "business class":
		p.CabinClass = "Business"
	case "premium economy", "premium":
		p.CabinClass = "Premium Economy"
	default:
		p.CabinClass = "Economy"
	}

	if p.Type == "flight" {
		if trimmedCarrier := strings.TrimSpace(p.Carrier); len(trimmedCarrier) == 2 {
			if al, ok := traveldata.GetAirline(trimmedCarrier); ok && al.Name != "" {
				p.Carrier = al.Name
			}
		}
	}
	if p.Origin != "" {
		p.Origin = strings.ToUpper(strings.TrimSpace(p.Origin))
		if p.OriginName == "" {
			if ap, ok := traveldata.GetAirport(p.Origin); ok {
				p.OriginName = ap.Name
			}
		}
	}
	if p.Destination != "" {
		p.Destination = strings.ToUpper(strings.TrimSpace(p.Destination))
		if p.DestinationName == "" {
			if ap, ok := traveldata.GetAirport(p.Destination); ok {
				p.DestinationName = ap.Name
			}
		}
	}
}

// ----------------------------------------------------------------------
// Pure-Go PDF Text Extractor (via github.com/ledongthuc/pdf)
// ----------------------------------------------------------------------

// ExtractPDFText extracts plain text from all pages of a PDF byte slice.
func ExtractPDFText(pdfBytes []byte) string {
	r, err := pdf.NewReader(bytes.NewReader(pdfBytes), int64(len(pdfBytes)))
	if err != nil {
		return ""
	}
	var out strings.Builder
	numPages := r.NumPage()
	for i := 1; i <= numPages; i++ {
		page := r.Page(i)
		if page.V.IsNull() {
			continue
		}
		rows, err := page.GetTextByRow()
		if err != nil {
			if txt, err2 := page.GetPlainText(nil); err2 == nil {
				out.WriteString(txt)
				out.WriteByte('\n')
			}
			continue
		}
		// Sort rows in ascending Position order (top-to-bottom in ledongthuc/pdf).
		for a := 1; a < len(rows); a++ {
			for b := a; b > 0 && rows[b-1].Position > rows[b].Position; b-- {
				rows[b-1], rows[b] = rows[b], rows[b-1]
			}
		}
		for _, row := range rows {
			var line strings.Builder
			for idx, word := range row.Content {
				if idx > 0 && !strings.HasSuffix(line.String(), " ") && !strings.HasPrefix(word.S, " ") {
					prev := row.Content[idx-1]
					if word.X-(prev.X+float64(len(prev.S))*prev.FontSize*0.35) > 2 {
						line.WriteByte(' ')
					}
				}
				line.WriteString(word.S)
			}
			s := strings.TrimSpace(line.String())
			if s != "" {
				out.WriteString(s)
				out.WriteByte('\n')
			}
		}
	}
	return out.String()
}

// ----------------------------------------------------------------------
// Deterministic Airline / Travel Confirmation Text Parser (Offline Fallback)
// ----------------------------------------------------------------------

var (
	reConfirmCode  = regexp.MustCompile(`(?i)(?:confirmation\s*(?:code|number|#)|record\s*locator|booking\s*ref(?:erence)?)\s*[:#]?\s*([A-Z0-9]{5,8})`)
	reFlightNum    = regexp.MustCompile(`\b(AA|DL|UA|B6|WN|AS|BA|LH|AF|KL|VS|AC|NH|JL|SQ|EK|QR|TK|IB|LX|EI|TP|AI)\s*(\d{1,4})\b`)
	reRouteHeader  = regexp.MustCompile(`\(([A-Z]{3})\s*[-–→]\s*([A-Z]{3})\)`)
	reLongDate     = regexp.MustCompile(`(?i)(?:Monday|Tuesday|Wednesday|Thursday|Friday|Saturday|Sunday),?\s*(January|February|March|April|May|June|July|August|September|October|November|December)\s*(\d{1,2}),?\s*(\d{4})`)
	reClock12h     = regexp.MustCompile(`(\d{1,2}:\d{2}\s*[AP]M)`)
	reSeat         = regexp.MustCompile(`(?i)Seat\s*[:#]?\s*(\d{1,2}[A-K])\b`)
	reClassCabin   = regexp.MustCompile(`(?i)Class\s*[:#]?\s*(Economy|Premium Economy|Business|First)(?:\s*\(([A-Z])\))?`)
	reTotalPrice   = regexp.MustCompile(`(?i)(?:Total\s*(?:cost|paid|price|amount)|Grand\s*total)\s*[:$]?\s*\$?\s*([0-9,]+\.[0-9]{2})`)
	reTicketNum    = regexp.MustCompile(`(?i)Ticket\s*#?\s*[:#]?\s*(\d{10,15})`)
	rePurchaseName = regexp.MustCompile(`(?m)Your\s*purchase[^\n]*\n+\s*([A-Z][A-Za-z'-]+(?:[ \t]+[A-Z][A-Za-z'-]+){1,3})`)
	reGmailHeader  = regexp.MustCompile(`(?m)^([A-Z][A-Za-z'-]+(?:[ \t]+[A-Z][A-Za-z'-]+){1,3})[ \t]*<([^@]+@[^>]+)>`)
)

func parseConfirmationFromText(text, filename string) *ParsedConfirmation {
	p := &ParsedConfirmation{
		Type:     "flight",
		TripType: "oneway",
		Currency: "USD",
		Status:   "confirmed",
	}

	if m := reConfirmCode.FindStringSubmatch(text); len(m) == 2 {
		p.ConfirmationCode = strings.ToUpper(m[1])
	}

	if m := reFlightNum.FindStringSubmatch(text); len(m) == 3 {
		carrierCode := strings.ToUpper(m[1])
		p.VehicleNumber = carrierCode + " " + m[2]
		if info, ok := traveldata.LookupFlight(carrierCode, time.Now()); ok && info.AirlineName != "" {
			p.Carrier = info.AirlineName
		} else {
			p.Carrier = carrierCode
		}
	}

	// Route pair from "(LGA - ORD)" in text or filename.
	if m := reRouteHeader.FindStringSubmatch(text); len(m) == 3 {
		p.Origin = strings.ToUpper(m[1])
		p.Destination = strings.ToUpper(m[2])
	} else if m := reRouteHeader.FindStringSubmatch(filename); len(m) == 3 {
		p.Origin = strings.ToUpper(m[1])
		p.Destination = strings.ToUpper(m[2])
	}

	// Travel date (e.g. "Monday, December 14, 2026" -> "2026-12-14").
	travelDate := ""
	if m := reLongDate.FindStringSubmatch(text); len(m) == 4 {
		if t, err := time.Parse("January 2 2006", fmt.Sprintf("%s %s %s", m[1], m[2], m[3])); err == nil {
			travelDate = t.Format("2006-01-02")
		}
	}

	// Find departure & arrival times (prefer times appearing after the confirmation code / date,
	// and strip browser print header timestamps like "12/16/26, 8:02 PM").
	rePrintStamp := regexp.MustCompile(`\b\d{1,2}/\d{1,2}/\d{2,4},?\s*\d{1,2}:\d{2}\s*[AP]M\b`)
	timeRegion := rePrintStamp.ReplaceAllString(text, "")
	if p.ConfirmationCode != "" {
		if idx := strings.Index(timeRegion, p.ConfirmationCode); idx >= 0 {
			timeRegion = timeRegion[idx:]
		}
	}
	times := reClock12h.FindAllStringSubmatch(timeRegion, 4)
	if len(times) >= 1 && travelDate != "" {
		if t24 := parse12hClock(times[0][1]); t24 != "" {
			p.DepartureTime = travelDate + " " + t24
		}
	}
	if len(times) >= 2 && travelDate != "" {
		if t24 := parse12hClock(times[1][1]); t24 != "" {
			p.ArrivalTime = travelDate + " " + t24
		}
	}

	if m := reSeat.FindStringSubmatch(text); len(m) == 2 {
		p.Seat = strings.ToUpper(m[1])
	}
	if m := reClassCabin.FindStringSubmatch(text); len(m) >= 2 {
		p.CabinClass = m[1]
		if len(m) >= 3 && m[2] != "" {
			p.BookingClass = strings.ToUpper(m[2])
		}
	}
	if m := reTotalPrice.FindStringSubmatch(text); len(m) == 2 {
		clean := strings.ReplaceAll(m[1], ",", "")
		if v, err := strconv.ParseFloat(clean, 64); err == nil {
			p.Price = v
		}
	}

	if m := rePurchaseName.FindStringSubmatch(text); len(m) == 2 {
		p.PassengerName = strings.TrimSpace(m[1])
	} else {
		for _, m := range reGmailHeader.FindAllStringSubmatch(text, -1) {
			email := strings.ToLower(m[2])
			if strings.Contains(email, "no-reply") || strings.Contains(email, "noreply") || strings.Contains(email, "info.") {
				continue
			}
			p.PassengerName = strings.TrimSpace(m[1])
			break
		}
	}

	if m := reTicketNum.FindStringSubmatch(text); len(m) == 2 {
		p.Notes = "Ticket #: " + m[1]
	}

	return p
}

func parse12hClock(raw string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	for _, layout := range []string{"3:04 PM", "3:04PM"} {
		if t, err := time.Parse(layout, cleaned); err == nil {
			return t.Format("15:04")
		}
	}
	return ""
}

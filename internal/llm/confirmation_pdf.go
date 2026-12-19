package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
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

// ParseConfirmationPDF extracts travel booking details from a PDF confirmation.
// Resolution order:
//   - Production (ENV=production):
//     1. Gemini multimodal API (if GEMINI_API_KEY is set) — reads raw PDF bytes directly.
//     2. OpenAI API (if OPENAI_API_KEY is set) — sends extracted PDF text.
//     3. Pure-Go PDF text extractor + deterministic confirmation parser (offline fallback).
//   - Local development & lower environments (ENV!=production):
//     1. Ollama API (/api/chat) — uses Ollama Cloud (gemma4:31b) when OLLAMA_API_KEY is set,
//     or local Docker Ollama (lfm3) otherwise.
//     2. OpenAI API (if OPENAI_API_KEY is set) — sends extracted PDF text.
//     3. Pure-Go PDF text extractor + deterministic confirmation parser (offline fallback).
func ParseConfirmationPDF(ctx context.Context, pdfBytes []byte, filename string) (*ParsedConfirmation, error) {
	if len(pdfBytes) == 0 {
		return nil, errors.New("empty PDF payload")
	}

	isProduction := strings.EqualFold(strings.TrimSpace(os.Getenv("ENV")), "production")
	if isProduction {
		if geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); geminiKey != "" {
			if parsed, model, err := parseWithGeminiPDF(ctx, geminiKey, pdfBytes); err == nil && parsed != nil {
				normalizeParsedConfirmation(parsed)
				parsed.ParserEngine = model
				telemetry.Log("info", "confirmation_pdf.parsed", map[string]any{
					"provider":      "gemini",
					"parser_engine": parsed.ParserEngine,
				})
				return parsed, nil
			} else if err != nil {
				log.Printf("confirmation_pdf: gemini (model=%s) failed for %q, falling back: %v", model, filename, err)
				telemetry.Log("error", "confirmation_pdf.llm_fallback", map[string]any{
					"provider": "gemini",
					"model":    model,
					"error":    err.Error(),
				})
			}
		}
	}

	extractedText := ExtractPDFText(pdfBytes)

	if !isProduction && strings.TrimSpace(extractedText) != "" {
		if parsed, model, err := parseWithOllamaText(ctx, extractedText); err == nil && parsed != nil {
			normalizeParsedConfirmation(parsed)
			parsed.ParserEngine = "ollama-" + model
			telemetry.Log("info", "confirmation_pdf.parsed", map[string]any{
				"provider":      "ollama",
				"parser_engine": parsed.ParserEngine,
			})
			return parsed, nil
		} else if err != nil {
			log.Printf("confirmation_pdf: ollama (model=%s) failed for %q, falling back: %v", model, filename, err)
			telemetry.Log("error", "confirmation_pdf.llm_fallback", map[string]any{
				"provider": "ollama",
				"model":    model,
				"error":    err.Error(),
			})
		}
	}

	if openaiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); openaiKey != "" && strings.TrimSpace(extractedText) != "" {
		if parsed, err := parseWithOpenAIText(ctx, openaiKey, extractedText); err == nil && parsed != nil {
			normalizeParsedConfirmation(parsed)
			parsed.ParserEngine = "openai-gpt-4o-mini"
			telemetry.Log("info", "confirmation_pdf.parsed", map[string]any{
				"provider":      "openai",
				"parser_engine": parsed.ParserEngine,
			})
			return parsed, nil
		} else if err != nil {
			log.Printf("confirmation_pdf: openai failed for %q, falling back: %v", filename, err)
			telemetry.Log("error", "confirmation_pdf.llm_fallback", map[string]any{
				"provider": "openai",
				"model":    "gpt-4o-mini",
				"error":    err.Error(),
			})
		}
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

func parseWithGeminiPDF(ctx context.Context, apiKey string, pdfBytes []byte) (*ParsedConfirmation, string, error) {
	model := resolveGeminiModel()
	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", model, apiKey)

	reqBody := map[string]any{
		"contents": []map[string]any{
			{
				"role": "user",
				"parts": []map[string]any{
					{"text": confirmationSystemPrompt},
					{
						"inlineData": map[string]string{
							"mimeType": "application/pdf",
							"data":     base64.StdEncoding.EncodeToString(pdfBytes),
						},
					},
				},
			},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0.1,
		},
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, model, err
	}

	httpClient := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, model, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, model, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, model, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, model, fmt.Errorf("Gemini HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var gemResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &gemResp); err != nil {
		return nil, model, err
	}
	if len(gemResp.Candidates) == 0 || len(gemResp.Candidates[0].Content.Parts) == 0 {
		return nil, model, errors.New("empty Gemini response")
	}

	jsonText := stripJSONFences(gemResp.Candidates[0].Content.Parts[0].Text)
	var out ParsedConfirmation
	if err := json.Unmarshal([]byte(jsonText), &out); err != nil {
		return nil, model, err
	}
	return &out, model, nil
}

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

func parseWithOllamaText(ctx context.Context, text string) (*ParsedConfirmation, string, error) {
	cfg := resolveOllamaConfig()
	if len(text) > 8000 {
		text = text[:8000]
	}

	reqBody := map[string]any{
		"model":  cfg.model,
		"stream": false,
		"think":  false,
		"format": "json",
		"options": map[string]any{
			"temperature": 0.1,
			"num_ctx":     8192,
			"num_predict": 512,
		},
		"messages": []map[string]string{
			{"role": "system", "content": confirmationSystemPrompt},
			{"role": "user", "content": text},
		},
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, cfg.model, err
	}

	httpClient := &http.Client{Timeout: 90 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.baseURL+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return nil, cfg.model, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.apiKey)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, cfg.model, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, cfg.model, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, cfg.model, fmt.Errorf("Ollama HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var ollamaResp struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &ollamaResp); err != nil {
		return nil, cfg.model, err
	}
	if strings.TrimSpace(ollamaResp.Message.Content) == "" {
		return nil, cfg.model, errors.New("empty Ollama response")
	}

	jsonText := stripJSONFences(ollamaResp.Message.Content)
	var out ParsedConfirmation
	if err := json.Unmarshal([]byte(jsonText), &out); err != nil {
		return nil, cfg.model, err
	}
	return &out, cfg.model, nil
}

func parseWithOpenAIText(ctx context.Context, apiKey, text string) (*ParsedConfirmation, error) {
	if len(text) > 24000 {
		text = text[:24000]
	}
	reqBody := map[string]any{
		"model": "gpt-4o-mini",
		"response_format": map[string]string{
			"type": "json_object",
		},
		"temperature": 0.1,
		"messages": []map[string]string{
			{"role": "system", "content": confirmationSystemPrompt},
			{"role": "user", "content": text},
		},
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	httpClient := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("OpenAI HTTP %d", resp.StatusCode)
	}

	var oaResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &oaResp); err != nil || len(oaResp.Choices) == 0 {
		return nil, errors.New("empty OpenAI response")
	}

	jsonText := stripJSONFences(oaResp.Choices[0].Message.Content)
	var out ParsedConfirmation
	if err := json.Unmarshal([]byte(jsonText), &out); err != nil {
		return nil, err
	}
	return &out, nil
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
	if p.Type == "" {
		p.Type = "flight"
	}
	if p.TripType == "" {
		p.TripType = "oneway"
	}
	if p.Currency == "" {
		p.Currency = "USD"
	}
	if p.Status == "" {
		p.Status = "confirmed"
	}
	if p.CabinClass == "" {
		p.CabinClass = "Economy"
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

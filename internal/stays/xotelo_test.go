package stays

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const ratesFixture = `{
  "result": [
    {
      "hotel_key": "g187421-d12345",
      "hotel_name": "The Cedar Forest Hills",
      "rates": [
        {"provider": "Booking.com", "rate": 189.0, "currency": "USD"},
        {"provider": "Expedia", "rate": 205.0, "currency": "USD"},
        {"provider": "Hotels.com", "rate": 199.0, "currency": "USD"}
      ]
    }
  ]
}`

const searchFixture = `{
  "result": {
    "hotels": [
      {"hotel_key": "wrong-miami", "hotel_name": "Cedar Hotel Miami Beach", "city": "Miami Beach"},
      {"hotel_key": "g187421-d12345", "hotel_name": "The Cedar Forest Hills", "city": "Forest Hills"}
    ]
  }
}`

type fixtureServer struct {
	*httptest.Server
	rateHits   *int32
	searchHits *int32
	lastKey    *string
}

func newFixtureServer(t *testing.T, ratesBody, searchBody string) *fixtureServer {
	t.Helper()
	rateHits := new(int32)
	searchHits := new(int32)
	lastKey := new(string)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/search":
			atomic.AddInt32(searchHits, 1)
			_, _ = w.Write([]byte(searchBody))
		case "/api/rates":
			atomic.AddInt32(rateHits, 1)
			*lastKey = r.URL.Query().Get("hotel_key")
			_, _ = w.Write([]byte(ratesBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return &fixtureServer{Server: server, rateHits: rateHits, searchHits: searchHits, lastKey: lastKey}
}

func newTestClient(server *fixtureServer) *XoteloClient {
	return NewXoteloClient(XoteloOptions{
		BaseURL: server.URL,
		Now:     func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) },
	})
}

func TestRate_PricesNightlyMedianFromSearchResolvedHotel(t *testing.T) {
	server := newFixtureServer(t, ratesFixture, searchFixture)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{
		HotelName: "The Cedar, 12-34 45th Ave, Forest Hills",
		CheckIn:   "2026-12-27",
		CheckOut:  "2026-12-29",
		Adults:    1,
		Currency:  "USD",
	})

	if quote.PricingStatus != PricingPriced {
		t.Fatalf("expected priced quote, got %q (%s)", quote.PricingStatus, quote.UnpricedReason)
	}
	if quote.Nights != 2 {
		t.Fatalf("expected 2 nights, got %d", quote.Nights)
	}
	if quote.NightlyUSD == nil || *quote.NightlyUSD != 199 {
		t.Fatalf("expected median nightly 199, got %v", quote.NightlyUSD)
	}
	if quote.TotalUSD == nil || *quote.TotalUSD != 398 {
		t.Fatalf("expected total 398 for two nights, got %v", quote.TotalUSD)
	}
	if quote.ObservationCount != 3 {
		t.Fatalf("expected 3 observations, got %d", quote.ObservationCount)
	}
	if got := *server.lastKey; got != "g187421-d12345" {
		t.Fatalf("expected the resolved Forest Hills hotel key, got %q", got)
	}
	if atomic.LoadInt32(server.searchHits) != 1 {
		t.Fatalf("expected one search call, got %d", *server.searchHits)
	}
}

func TestRate_DoesNotInventAPriceWhenProviderIsUnavailable(t *testing.T) {
	server := newFixtureServer(t, `{"result": {"unexpected": "shape"}}`, searchFixture)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{
		HotelName: "The Cedar Forest Hills",
		CheckIn:   "2026-12-27",
		CheckOut:  "2026-12-28",
	})

	if quote.PricingStatus != PricingUnpriced {
		t.Fatalf("expected unpriced quote, got %q", quote.PricingStatus)
	}
	if quote.NightlyUSD != nil || quote.TotalUSD != nil {
		t.Fatalf("unpriced quote must not carry numbers: %+v", quote)
	}
	if quote.UnpricedReason != "no_rates_returned" {
		t.Fatalf("expected no_rates_returned, got %q", quote.UnpricedReason)
	}
	if len(quote.Links) == 0 {
		t.Fatal("unpriced quote must offer a link so the traveler can price it")
	}
}

func TestRate_NormalisesStayTotalsToNightly(t *testing.T) {
	body := `{"result":[{"rates":[{"provider":"A","total":420.0},{"provider":"B","total":460.0}]}]}`
	server := newFixtureServer(t, body, searchFixture)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{
		HotelKey: "g187421-d12345",
		CheckIn:  "2026-12-27",
		CheckOut: "2026-12-29",
	})
	if quote.PricingStatus != PricingPriced {
		t.Fatalf("expected priced quote from totals, got %q", quote.PricingStatus)
	}
	if quote.NightlyUSD == nil || *quote.NightlyUSD != 220 {
		t.Fatalf("expected nightly 220 from 440 median total over 2 nights, got %v", quote.NightlyUSD)
	}
}

func TestRate_MissingDatesIsUnpriced(t *testing.T) {
	server := newFixtureServer(t, ratesFixture, searchFixture)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{HotelName: "The Cedar"})
	if quote.PricingStatus != PricingUnpriced || quote.UnpricedReason != "missing_stay_dates" {
		t.Fatalf("expected missing_stay_dates, got %q/%q", quote.PricingStatus, quote.UnpricedReason)
	}
	if quote.NightlyUSD != nil {
		t.Fatal("must not price a stay without dates")
	}
}

func TestRate_UnnamedStayIsUnpriced(t *testing.T) {
	server := newFixtureServer(t, ratesFixture, searchFixture)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{CheckIn: "2026-12-27", CheckOut: "2026-12-28"})
	if quote.PricingStatus != PricingUnpriced || quote.UnpricedReason != "no_stay_named" {
		t.Fatalf("expected no_stay_named, got %q/%q", quote.PricingStatus, quote.UnpricedReason)
	}
}

func TestRate_CachesIdenticalRequests(t *testing.T) {
	server := newFixtureServer(t, ratesFixture, searchFixture)
	client := newTestClient(server)

	request := RateRequest{
		HotelKey: "g187421-d12345",
		CheckIn:  "2026-12-27",
		CheckOut: "2026-12-29",
	}
	for i := 0; i < 3; i++ {
		if quote := client.Rate(context.Background(), request); quote.PricingStatus != PricingPriced {
			t.Fatalf("call %d: expected priced quote, got %q", i, quote.PricingStatus)
		}
	}
	if got := atomic.LoadInt32(server.rateHits); got != 1 {
		t.Fatalf("expected 1 upstream rate call, got %d", got)
	}
}

func TestRate_HotelSearchMissIsUnpriced(t *testing.T) {
	server := newFixtureServer(t, ratesFixture, `{"result":{"hotels":[]}}`)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{
		HotelName: "Nonexistent Lodge",
		CheckIn:   "2026-12-27",
		CheckOut:  "2026-12-28",
	})
	if quote.PricingStatus != PricingUnpriced || quote.UnpricedReason != "hotel_not_found" {
		t.Fatalf("expected hotel_not_found, got %q/%q", quote.PricingStatus, quote.UnpricedReason)
	}
	if atomic.LoadInt32(server.rateHits) != 0 {
		t.Fatal("should not call the rates endpoint without a hotel key")
	}
}

func TestRate_IgnoresNonRateMetadataFields(t *testing.T) {
	// Payload contains realistic metadata keys (tax_amount, exchange_rate, total_reviews,
	// discount_amount) alongside actual rate items; only explicit rate fields may be used.
	body := `{
	  "result": {
	    "exchange_rate": 1.08,
	    "total_reviews": 1240,
	    "tax_amount": 24.5,
	    "rates": [
	      {"provider": "Booking.com", "rate": 210.0, "tax_amount": 28.0, "discount_amount": 15.0},
	      {"provider": "Expedia", "price": 230.0, "total_results": 99}
	    ]
	  }
	}`
	server := newFixtureServer(t, body, searchFixture)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{
		HotelKey: "g187421-d12345",
		CheckIn:  "2026-12-27",
		CheckOut: "2026-12-29",
		Currency: "USD",
	})
	if quote.PricingStatus != PricingPriced {
		t.Fatalf("expected priced quote, got %q (%s)", quote.PricingStatus, quote.UnpricedReason)
	}
	if quote.ObservationCount != 2 {
		t.Fatalf("expected exactly 2 rate observations, got %d", quote.ObservationCount)
	}
	if quote.NightlyUSD == nil || *quote.NightlyUSD != 220 {
		t.Fatalf("expected median nightly 220, got %v", quote.NightlyUSD)
	}
}

func TestRate_RejectsZeroOverlapHotelMatch(t *testing.T) {
	unrelatedSearch := `{"result":{"hotels":[{"hotel_key":"unrelated-1","hotel_name":"Grand Plaza Resort Cancun","city":"Cancun"}]}}`
	server := newFixtureServer(t, ratesFixture, unrelatedSearch)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{
		HotelName: "The Cedar Forest Hills",
		CheckIn:   "2026-12-27",
		CheckOut:  "2026-12-28",
	})
	if quote.PricingStatus != PricingUnpriced || quote.UnpricedReason != "hotel_not_found" {
		t.Fatalf("expected hotel_not_found on zero-overlap search hit, got %q/%q", quote.PricingStatus, quote.UnpricedReason)
	}
	if atomic.LoadInt32(server.rateHits) != 0 {
		t.Fatal("must not query rates for an unrelated hotel")
	}
}

func TestRate_CachesHotelKeyAcrossDateRanges(t *testing.T) {
	server := newFixtureServer(t, ratesFixture, searchFixture)
	client := newTestClient(server)

	dates := [][2]string{
		{"2026-12-20", "2026-12-22"},
		{"2026-12-27", "2026-12-29"},
		{"2027-01-03", "2027-01-05"},
	}
	for _, d := range dates {
		q := client.Rate(context.Background(), RateRequest{
			HotelName: "The Cedar Forest Hills",
			CityHint:  "Forest Hills",
			CheckIn:   d[0],
			CheckOut:  d[1],
		})
		if q.PricingStatus != PricingPriced {
			t.Fatalf("dates %v: expected priced quote, got %q", d, q.PricingStatus)
		}
	}
	if got := atomic.LoadInt32(server.searchHits); got != 1 {
		t.Fatalf("expected 1 hotel-key search across %d date ranges, got %d", len(dates), got)
	}
	if got := atomic.LoadInt32(server.rateHits); got != int32(len(dates)) {
		t.Fatalf("expected %d rate calls, got %d", len(dates), got)
	}
}

func TestRate_UnsupportedCurrencyIsUnpriced(t *testing.T) {
	server := newFixtureServer(t, ratesFixture, searchFixture)
	client := newTestClient(server)

	quote := client.Rate(context.Background(), RateRequest{
		HotelKey: "g187421-d12345",
		CheckIn:  "2026-12-27",
		CheckOut: "2026-12-28",
		Currency: "EUR",
	})
	if quote.PricingStatus != PricingUnpriced || quote.UnpricedReason != "unsupported_currency" {
		t.Fatalf("expected unsupported_currency, got %q/%q", quote.PricingStatus, quote.UnpricedReason)
	}
	if quote.NightlyUSD != nil || quote.TotalUSD != nil {
		t.Fatal("non-USD quote must not populate USD fields")
	}
}

func TestNightsBetween(t *testing.T) {
	if got := nightsBetween("2026-12-27", "2026-12-29"); got != 2 {
		t.Fatalf("expected 2 nights, got %d", got)
	}
	if got := nightsBetween("2026-12-29", "2026-12-27"); got != 0 {
		t.Fatalf("negative stays must clamp to 0, got %d", got)
	}
	if got := nightsBetween("bad", "2026-12-27"); got != 0 {
		t.Fatalf("invalid dates must yield 0, got %d", got)
	}
}

func TestProviderFromEnv_CanBeDisabled(t *testing.T) {
	t.Setenv("STAYS_RATES_DISABLED", "true")
	if provider := ProviderFromEnv(); provider != nil {
		t.Fatalf("expected nil provider when disabled, got %T", provider)
	}
	t.Setenv("STAYS_RATES_DISABLED", "false")
	if provider := ProviderFromEnv(); provider == nil {
		t.Fatal("expected a provider when enabled")
	}
}

func TestStayLinks(t *testing.T) {
	links := stayLinks("The Cedar Forest Hills")
	if len(links) != 1 || !strings.Contains(links[0].URL, "google.com/travel/hotels") {
		t.Fatalf("unexpected stay links: %+v", links)
	}
}

func TestExtractPropertySearchQuery(t *testing.T) {
	name, city := extractPropertySearchQuery("The Cedar, 12-34 45th Ave, Forest Hills", "")
	if name != "The Cedar" || city != "Forest Hills" {
		t.Fatalf("got (%q, %q), want (%q, %q)", name, city, "The Cedar", "Forest Hills")
	}

	// Explicit cityHint is preserved.
	name2, city2 := extractPropertySearchQuery("The Cedar, 12-34 45th Ave, Forest Hills", "Queens")
	if name2 != "The Cedar" || city2 != "Queens" {
		t.Fatalf("got (%q, %q), want (%q, %q)", name2, city2, "The Cedar", "Queens")
	}

	// Plain hotel name without street address stays unchanged.
	name3, city3 := extractPropertySearchQuery("The Cedar Forest Hills", "New York")
	if name3 != "The Cedar Forest Hills" || city3 != "New York" {
		t.Fatalf("got (%q, %q)", name3, city3)
	}
}

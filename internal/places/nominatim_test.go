package places

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const nominatimSearchFixture = `[
  {
    "place_id": 1001,
    "lat": "41.8781",
    "lon": "-87.6298",
    "class": "boundary",
    "type": "administrative",
    "addresstype": "city",
    "display_name": "Chicago, Cook County, Illinois, United States",
    "importance": 0.92,
    "address": {"city": "Chicago", "state": "Illinois", "country": "United States", "country_code": "us"}
  },
  {
    "place_id": 1002,
    "lat": "41.8789",
    "lon": "-87.6359",
    "class": "building",
    "type": "house",
    "addresstype": "house",
    "display_name": "233, South Wacker Drive, Loop, Chicago, Cook County, Illinois, 60606, United States",
    "importance": 0.42,
    "address": {
      "house_number": "233",
      "road": "South Wacker Drive",
      "suburb": "Loop",
      "city": "Chicago",
      "state": "Illinois",
      "postcode": "60606",
      "country": "United States",
      "country_code": "us"
    }
  }
]`

func newTestNominatim(t *testing.T, body string, hits *int32) *NominatimClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		if ua := r.Header.Get("User-Agent"); ua == "" {
			t.Errorf("request missing User-Agent; Nominatim requires one")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return NewNominatimClient(NominatimOptions{
		BaseURL:     server.URL,
		UserAgent:   "travel-app-test/1.0",
		MinInterval: time.Millisecond,
	})
}

func TestNominatimLookup_PrefersStreetAddressOverCityBoundary(t *testing.T) {
	var hits int32
	client := newTestNominatim(t, nominatimSearchFixture, &hits)

	place, err := client.Lookup(context.Background(), "233 S Wacker Dr, Chicago")
	if err != nil {
		t.Fatalf("Lookup returned error: %v", err)
	}
	if place.HouseNumber != "233" {
		t.Fatalf("expected house number 233, got %q (display %q)", place.HouseNumber, place.DisplayName)
	}
	if place.Road != "South Wacker Drive" {
		t.Fatalf("expected South Wacker Drive, got %q", place.Road)
	}
	if place.City != "Chicago" {
		t.Fatalf("expected Chicago, got %q", place.City)
	}
	if got, want := place.AddrLine(), "233 South Wacker Drive, Chicago"; got != want {
		t.Fatalf("AddrLine = %q, want %q", got, want)
	}
	if place.Source != "nominatim" {
		t.Fatalf("expected source nominatim, got %q", place.Source)
	}
	if place.LodgingKind() != "home" {
		t.Fatalf("a house must not be classified as a hotel, got %q", place.LodgingKind())
	}
}

func TestNominatimLookup_CachesRepeatedQueries(t *testing.T) {
	var hits int32
	client := newTestNominatim(t, nominatimSearchFixture, &hits)

	for i := 0; i < 3; i++ {
		if _, err := client.Lookup(context.Background(), "233 S Wacker Dr, Chicago"); err != nil {
			t.Fatalf("Lookup %d failed: %v", i, err)
		}
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected 1 upstream request thanks to caching, got %d", got)
	}
}

func TestNominatimLookup_NoMatch(t *testing.T) {
	var hits int32
	client := newTestNominatim(t, `[]`, &hits)

	if _, err := client.Lookup(context.Background(), "nowhere at all"); err == nil {
		t.Fatal("expected ErrNoMatch for an empty result set")
	}
}

func TestNominatimReverse_DecodesAddress(t *testing.T) {
	reverseFixture := `{
    "lat": "40.7447",
    "lon": "-73.9485",
    "class": "tourism",
    "type": "hotel",
    "addresstype": "hotel",
    "display_name": "The Cedar, 12-34 45th Avenue, Forest Hills, Queens, New York, 11101, United States",
    "address": {"house_number": "12-34", "road": "45th Avenue", "city": "Forest Hills", "country": "United States", "country_code": "us"}
  }`
	client := newTestNominatim(t, reverseFixture, nil)

	place, err := client.Reverse(context.Background(), Point{Lat: 40.7447, Lon: -73.9485})
	if err != nil {
		t.Fatalf("Reverse failed: %v", err)
	}
	if place.LodgingKind() != "hotel" {
		t.Fatalf("expected hotel classification, got %q", place.LodgingKind())
	}
	if place.AddrLine() != "12-34 45th Avenue, Forest Hills" {
		t.Fatalf("unexpected AddrLine %q", place.AddrLine())
	}
}

func TestPlaceLodgingKind(t *testing.T) {
	cases := []struct {
		name  string
		place Place
		want  string
	}{
		{"hotel tag", Place{Class: "tourism", Type: "hotel"}, "hotel"},
		{"guest house", Place{Class: "tourism", Type: "guest_house"}, "hotel"},
		{"apartments", Place{Class: "building", Type: "apartments"}, "apartment"},
		{"house", Place{Class: "building", Type: "house"}, "home"},
		{"untagged building", Place{Class: "building", Type: "yes"}, "apartment"},
		{"tourism museum", Place{Class: "tourism", Type: "museum"}, "unknown"},
		{"bare address", Place{Class: "place", Type: "neighbourhood"}, "unknown"},
	}
	for _, tc := range cases {
		if got := tc.place.LodgingKind(); got != tc.want {
			t.Errorf("%s: LodgingKind = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestHaversineKm_KnownDistance(t *testing.T) {
	// JFK -> LGA is ~17-18 km great-circle.
	jfk := Point{Lat: 40.6413, Lon: -73.7781}
	lga := Point{Lat: 40.7769, Lon: -73.8740}
	got := HaversineKm(jfk, lga)
	if got < 16 || got > 19 {
		t.Fatalf("JFK→LGA = %.1f km, want ~17.5", got)
	}
}

func TestPlaceJSONRoundTripKeepsPoint(t *testing.T) {
	place := Place{Query: "x", Point: Point{Lat: 1.5, Lon: -2.5}, Class: "building", Type: "house"}
	raw, err := json.Marshal(place)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Place
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Point != place.Point {
		t.Fatalf("point round trip lost data: %+v", back.Point)
	}
}

func TestNominatimLookup_CoalescesConcurrentRequests(t *testing.T) {
	var hits int32
	gate := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		<-gate
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(nominatimSearchFixture))
	}))
	t.Cleanup(server.Close)

	client := NewNominatimClient(NominatimOptions{
		BaseURL:     server.URL,
		UserAgent:   "travel-app-test/1.0",
		MinInterval: time.Millisecond,
	})

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := client.Lookup(context.Background(), "233 S Wacker Dr, Chicago")
			if err != nil {
				errs <- err
				return
			}
			if p.HouseNumber != "233" {
				errs <- context.DeadlineExceeded
			}
		}()
	}

	// Give workers time to pile onto the in-flight call, then release it.
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Lookup failed: %v", err)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected 1 coalesced upstream hit across %d workers, got %d", workers, got)
	}
}

func TestNominatimLookup_LeaderCancellationDoesNotPoisonWaiter(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(nominatimSearchFixture))
	}))
	t.Cleanup(server.Close)

	client := NewNominatimClient(NominatimOptions{
		BaseURL:     server.URL,
		UserAgent:   "travel-app-test/1.0",
		MinInterval: time.Millisecond,
	})

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() {
		_, err := client.Lookup(leaderCtx, "233 S Wacker Dr, Chicago")
		leaderDone <- err
	}()

	select {
	case <-started:
	case err := <-leaderDone:
		t.Fatalf("leader returned before reaching server: %v", err)
	}

	waiterDone := make(chan error, 1)
	go func() {
		p, err := client.Lookup(context.Background(), "233 S Wacker Dr, Chicago")
		if err != nil {
			waiterDone <- err
			return
		}
		if p.HouseNumber != "233" {
			waiterDone <- context.DeadlineExceeded
			return
		}
		waiterDone <- nil
	}()

	time.Sleep(20 * time.Millisecond)
	cancelLeader()
	if err := <-leaderDone; err == nil {
		t.Fatal("expected canceled leader to return an error")
	}

	close(release)
	if err := <-waiterDone; err != nil {
		t.Fatalf("waiter should succeed even after leader canceled, got: %v", err)
	}
}

func TestNominatimLookup_FallsBackByStrippingFloorAndPlaceName(t *testing.T) {
	var seenQueries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		seenQueries = append(seenQueries, q)
		w.Header().Set("Content-Type", "application/json")
		switch q {
		case "350 5th Ave, New York":
			_, _ = w.Write([]byte(`[{"place_id":2001,"lat":"40.7484","lon":"-73.9857","class":"building","type":"office","display_name":"350 5th Avenue, New York","address":{"house_number":"350","road":"5th Avenue","city":"New York"}}]`))
		case "12-34 45th Ave, Forest Hills":
			_, _ = w.Write([]byte(`[{"place_id":2002,"lat":"40.7495","lon":"-73.9395","class":"building","type":"apartments","display_name":"12-34 45th Avenue, Forest Hills","address":{"house_number":"12-34","road":"45th Avenue","city":"Forest Hills"}}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(server.Close)

	client := NewNominatimClient(NominatimOptions{
		BaseURL:     server.URL,
		UserAgent:   "travel-app-test/1.0",
		MinInterval: time.Millisecond,
	})

	p1, err := client.Lookup(context.Background(), "350 5th Ave, 5th Floor, New York")
	if err != nil {
		t.Fatalf("expected floor-stripped fallback to succeed, got: %v", err)
	}
	if p1.HouseNumber != "350" {
		t.Fatalf("expected house number 350, got %q", p1.HouseNumber)
	}

	p2, err := client.Lookup(context.Background(), "The Cedar, 12-34 45th Ave, Forest Hills")
	if err != nil {
		t.Fatalf("expected place-name-stripped fallback to succeed, got: %v", err)
	}
	if p2.HouseNumber != "12-34" {
		t.Fatalf("expected hyphenated house number 12-34, got %q", p2.HouseNumber)
	}
	if len(seenQueries) < 4 {
		t.Fatalf("expected fallback queries to be attempted, saw %v", seenQueries)
	}
}

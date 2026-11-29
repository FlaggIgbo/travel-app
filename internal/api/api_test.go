package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
	"travel-app/internal/llm"
)

func setupTestRouter(t *testing.T) (*gin.Engine, *db.DB, func()) {
	gin.SetMode(gin.TestMode)
	tempDir, err := os.MkdirTemp("", "api_test_*")
	if err != nil {
		t.Fatal(err)
	}

	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(tempDir, "db"), 0755)
	os.WriteFile(filepath.Join(tempDir, "db", "schema.sql"), schemaData, 0644)

	database, err := db.New(tempDir)
	if err != nil {
		t.Fatal(err)
	}

	handler := &API{DB: database}
	router := gin.New()
	router.POST("/api/llm/flights/search", handler.LLMFlightSearch)
	router.GET("/api/bookings", handler.ListBookings)
	router.POST("/api/bookings", handler.CreateBooking)

	cleanup := func() {
		database.Close()
		os.RemoveAll(tempDir)
	}
	return router, database, cleanup
}

func TestLLMFlightSearch(t *testing.T) {
	router, _, cleanup := setupTestRouter(t)
	defer cleanup()

	body, _ := json.Marshal(llm.LLMSearchRequest{
		Prompt: "Find flights from JFK to London next month",
	})
	req, _ := http.NewRequest("POST", "/api/llm/flights/search", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestBookingsAPI(t *testing.T) {
	router, _, cleanup := setupTestRouter(t)
	defer cleanup()

	// 1. Create booking
	newBooking := db.Booking{
		Type:             "train",
		ConfirmationCode: "TRAIN-77",
		Carrier:          "Amtrak",
		Origin:           "NYP",
		Destination:      "BOS",
		DepartureTime:    "2026-12-10 10:00",
		ArrivalTime:      "2026-12-10 14:15",
		PassengerName:    "Jane Doe",
		Price:            95.0,
	}
	body, _ := json.Marshal(newBooking)
	req, _ := http.NewRequest("POST", "/api/bookings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("Expected status 201, got %d: %s", w.Code, w.Body.String())
	}

	// 2. List bookings
	req, _ = http.NewRequest("GET", "/api/bookings", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", w.Code)
	}

	// 3. Create Hotel booking
	hotelBooking := db.Booking{
		Type:             db.BookingTypeHotel,
		ConfirmationCode: "HTL-101",
		Carrier:          "Hyatt",
		Origin:           "TYO",
		Destination:      "PROP",
		DepartureTime:    "2026-12-15 15:00",
		ArrivalTime:      "2026-12-18 11:00",
		PassengerName:    "Jane Doe",
		Price:            350.0,
	}
	body, _ = json.Marshal(hotelBooking)
	req, _ = http.NewRequest("POST", "/api/bookings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("Expected status 201 for hotel booking, got %d: %s", w.Code, w.Body.String())
	}

	// 4. Create Airbnb booking
	airbnbBooking := db.Booking{
		Type:             db.BookingTypeAirbnb,
		ConfirmationCode: "BNB-202",
		Carrier:          "Airbnb",
		Origin:           "LON",
		Destination:      "PROP",
		DepartureTime:    "2026-12-20 15:00",
		ArrivalTime:      "2026-12-24 10:00",
		PassengerName:    "Jane Doe",
		Price:            480.0,
	}
	body, _ = json.Marshal(airbnbBooking)
	req, _ = http.NewRequest("POST", "/api/bookings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("Expected status 201 for airbnb booking, got %d: %s", w.Code, w.Body.String())
	}

	// 5. Test invalid booking type
	invalidBooking := db.Booking{
		Type:             db.BookingType("invalid-type"),
		ConfirmationCode: "INV-999",
		Carrier:          "Spaceship",
		Origin:           "EARTH",
		Destination:      "MARS",
		PassengerName:    "Jane Doe",
		Price:            1000.0,
	}
	body, _ = json.Marshal(invalidBooking)
	req, _ = http.NewRequest("POST", "/api/bookings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400 for invalid booking type, got %d: %s", w.Code, w.Body.String())
	}
}

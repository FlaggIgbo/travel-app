package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
	"travel-app/internal/llm"
	"travel-app/internal/session"
	"travel-app/internal/session/testvalkey"
)

type mockOAuthProfiles struct {
	googleSub           string
	googleEmail         string
	googleEmailVerified bool
	googleName          string
	googlePicture       string

	githubID            int64
	githubLogin         string
	githubName          string
	githubAvatar        string
	githubEmail         string
	githubEmailVerified bool
}

type handlerRoundTripper struct {
	handler http.Handler
}

func (h handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func setupTestRouter(t *testing.T, enableDemo bool, profiles *mockOAuthProfiles) (*gin.Engine, *db.DB, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tempDir, err := os.MkdirTemp("", "api_test_*")
	if err != nil {
		t.Fatal(err)
	}

	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "db"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "db", "schema.sql"), schemaData, 0644); err != nil {
		t.Fatal(err)
	}

	if os.Getenv("TURSO_DATABASE_URL") == "" && os.Getenv("LIBSQL_URL") == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso DB API test")
	}
	database, err := db.New(tempDir)
	if err != nil {
		t.Fatal(err)
	}

	if profiles == nil {
		profiles = &mockOAuthProfiles{
			googleSub:           "google-sub-123",
			googleEmail:         "traveler@example.com",
			googleEmailVerified: true,
			googleName:          "Taylor Swiftfoot",
			googlePicture:       "https://example.com/taylor.png",
			githubID:            424242,
			githubLogin:         "taylorgit",
			githubName:          "Taylor GitHub",
			githubAvatar:        "https://example.com/taylor-gh.png",
			githubEmail:         "traveler@example.com",
			githubEmailVerified: true,
		}
	}

	mockProviderHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/google/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if r.FormValue("code_verifier") == "" {
				http.Error(w, "missing pkce verifier", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"access_token": "mock-google-token",
				"token_type":   "Bearer",
			})
		case "/google/userinfo":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":            profiles.googleSub,
				"email":          profiles.googleEmail,
				"email_verified": profiles.googleEmailVerified,
				"name":           profiles.googleName,
				"picture":        profiles.googlePicture,
			})
		case "/github/token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"access_token": "mock-github-token",
				"token_type":   "bearer",
			})
		case "/github/user":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         profiles.githubID,
				"login":      profiles.githubLogin,
				"name":       profiles.githubName,
				"avatar_url": profiles.githubAvatar,
				"email":      nil, // simulate private email on /user
			})
		case "/github/emails":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"email":    profiles.githubEmail,
					"primary":  true,
					"verified": profiles.githubEmailVerified,
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	const mockBase = "https://oauth.test"
	oauthCfg := &OAuthConfig{
		BaseURL:         "http://localhost:5173",
		EnableDemoLogin: enableDemo,
		HTTPClient:      &http.Client{Transport: handlerRoundTripper{handler: mockProviderHandler}},
		Google: &OAuthProviderConfig{
			ClientID:     "test-google-id",
			ClientSecret: "test-google-secret",
			AuthURL:      mockBase + "/google/authorize",
			TokenURL:     mockBase + "/google/token",
			UserInfoURL:  mockBase + "/google/userinfo",
			Scopes:       []string{"openid", "email", "profile"},
			UsePKCE:      true,
		},
		GitHub: &OAuthProviderConfig{
			ClientID:     "test-github-id",
			ClientSecret: "test-github-secret",
			AuthURL:      mockBase + "/github/authorize",
			TokenURL:     mockBase + "/github/token",
			UserInfoURL:  mockBase + "/github/user",
			EmailsURL:    mockBase + "/github/emails",
			Scopes:       []string{"read:user", "user:email"},
			UsePKCE:      false,
		},
	}

	valkeyURL, stopValkey := testvalkey.Start(t)
	valkeyStore, err := session.NewValkeyStore(valkeyURL)
	if err != nil {
		stopValkey()
		t.Fatal(err)
	}

	handler := &API{
		DB:       database,
		Sessions: valkeyStore,
		OAuth:    oauthCfg,
	}
	router := gin.New()
	router.POST("/api/llm/flights/search", handler.LLMFlightSearch)
	router.GET("/api/auth/google", handler.OAuthStartProvider("google"))
	router.GET("/api/auth/google/callback", handler.OAuthCallbackProvider("google"))
	router.GET("/api/auth/github", handler.OAuthStartProvider("github"))
	router.GET("/api/auth/github/callback", handler.OAuthCallbackProvider("github"))
	router.POST("/api/auth/demo", handler.DemoLogin)
	router.POST("/api/auth/logout", handler.Logout)
	router.GET("/api/auth/me", handler.Me)

	bookings := router.Group("/api/bookings", handler.RequireAuth())
	bookings.GET("", handler.ListBookings)
	bookings.GET("/:id", handler.GetBooking)
	bookings.POST("", handler.CreateBooking)
	bookings.PUT("/:id", handler.UpdateBooking)
	bookings.DELETE("/:id", handler.DeleteBooking)

	cleanup := func() {
		valkeyStore.Close()
		stopValkey()
		database.Close()
		os.RemoveAll(tempDir)
	}
	return router, database, cleanup
}

func completeOAuthLogin(t *testing.T, router *gin.Engine, provider string) (*http.Cookie, string) {
	t.Helper()

	// Step 1: start OAuth
	req, _ := http.NewRequest("GET", "/api/auth/"+provider+"?next=/bookings", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("Expected 302 from /api/auth/%s, got %d: %s", provider, w.Code, w.Body.String())
	}

	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("Invalid redirect Location: %v", err)
	}
	state := loc.Query().Get("state")
	if state == "" {
		t.Fatalf("Expected state query param in redirect %s", loc.String())
	}

	var stateCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == OAuthStateCookieName {
			stateCookie = c
		}
	}
	if stateCookie == nil {
		t.Fatalf("Expected %s cookie to be set", OAuthStateCookieName)
	}

	// Step 2: callback
	cbReq, _ := http.NewRequest("GET", "/api/auth/"+provider+"/callback?code=mock-code&state="+url.QueryEscape(state), nil)
	cbReq.AddCookie(stateCookie)
	cbW := httptest.NewRecorder()
	router.ServeHTTP(cbW, cbReq)
	if cbW.Code != http.StatusFound {
		t.Fatalf("Expected 302 from callback, got %d: %s", cbW.Code, cbW.Body.String())
	}

	var sessionCookie *http.Cookie
	for _, c := range cbW.Result().Cookies() {
		if c.Name == SessionCookieName && c.Value != "" {
			sessionCookie = c
		}
	}
	return sessionCookie, cbW.Header().Get("Location")
}

func TestLLMFlightSearch(t *testing.T) {
	router, _, cleanup := setupTestRouter(t, false, nil)
	defer cleanup()

	// Valid structured search succeeds without requiring an LLM provider.
	body, _ := json.Marshal(llm.LLMSearchRequest{
		Origin:        "JFK",
		Destination:   "LHR",
		DepartureDate: "2027-01-15",
		TripType:      "oneway",
	})
	req, _ := http.NewRequest("POST", "/api/llm/flights/search", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestLLMFlightSearch_ValidationReturns422(t *testing.T) {
	router, _, cleanup := setupTestRouter(t, false, nil)
	defer cleanup()

	body, _ := json.Marshal(llm.LLMSearchRequest{
		Origin:        "JFK",
		Destination:   "NARNIA",
		DepartureDate: "2027-01-15",
		TripType:      "oneway",
	})
	req, _ := http.NewRequest("POST", "/api/llm/flights/search", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("Expected status 422, got %d: %s", w.Code, w.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("failed to parse 422 body: %v", err)
	}
	if payload["clarificationQuestion"] == "" {
		t.Fatalf("expected clarificationQuestion in 422 response, got %v", payload)
	}
}

func TestLLMFlightSearch_LLMUnavailableReturns503(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OLLAMA_API_KEY", "")

	origGw := llm.DefaultGateway()
	t.Cleanup(func() { llm.SetDefaultGateway(origGw) })
	llm.SetDefaultGateway(llm.NewGateway(llm.WithProviders()))

	router, _, cleanup := setupTestRouter(t, false, nil)
	defer cleanup()

	body, _ := json.Marshal(llm.LLMSearchRequest{
		Prompt: "Fly from NYC to London next Friday",
	})
	req, _ := http.NewRequest("POST", "/api/llm/flights/search", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("Expected status 503 when LLM gateway is unavailable, got %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Retry-After") != "5" {
		t.Fatalf("Expected Retry-After: 5 header, got %q", w.Header().Get("Retry-After"))
	}
}

type staticGatewayFunc func(ctx context.Context, req llm.GatewayRequest) (*llm.GatewayResponse, error)

func (f staticGatewayFunc) Execute(ctx context.Context, req llm.GatewayRequest) (*llm.GatewayResponse, error) {
	return f(ctx, req)
}

func TestLLMFlightSearch_UsesInjectedAPIGateway(t *testing.T) {
	// Point the package-level DefaultGateway to an empty gateway (would return 503).
	origGw := llm.DefaultGateway()
	t.Cleanup(func() { llm.SetDefaultGateway(origGw) })
	llm.SetDefaultGateway(llm.NewGateway(llm.WithProviders()))

	var injectedCalled bool
	injectedGW := staticGatewayFunc(func(ctx context.Context, req llm.GatewayRequest) (*llm.GatewayResponse, error) {
		injectedCalled = true
		return &llm.GatewayResponse{
			RawJSON:  []byte(`{"origin":"","destination":"","departureDate":"","cabinClass":"","tripType":"oneway"}`),
			Provider: "injected-mock",
			Model:    "mock",
			Engine:   "mock",
		}, nil
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	apiHandler := &API{Gateway: injectedGW}
	r.POST("/api/llm/flights/search", apiHandler.LLMFlightSearch)

	body, _ := json.Marshal(llm.LLMSearchRequest{Prompt: "Find me a flight sometime"})
	req, _ := http.NewRequest("POST", "/api/llm/flights/search", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if !injectedCalled {
		t.Fatalf("expected API.Gateway to be invoked instead of llm.DefaultGateway (status=%d body=%s)", w.Code, w.Body.String())
	}
}

func TestOldEmailLoginRemoved(t *testing.T) {
	router, _, cleanup := setupTestRouter(t, false, nil)
	defer cleanup()

	for _, path := range []string{"/api/auth/login", "/api/auth/register"} {
		req, _ := http.NewRequest("POST", path, bytes.NewBufferString(`{"email":"alex@travelapp.demo"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("Expected 404 for removed route %s, got %d", path, w.Code)
		}
	}
}

func TestDemoLoginGatedByFlag(t *testing.T) {
	// Disabled by default
	routerOff, _, cleanupOff := setupTestRouter(t, false, nil)
	defer cleanupOff()

	req, _ := http.NewRequest("POST", "/api/auth/demo", nil)
	w := httptest.NewRecorder()
	routerOff.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("Expected 404 when ENABLE_DEMO_LOGIN=false, got %d", w.Code)
	}

	// Enabled when flag is true
	routerOn, _, cleanupOn := setupTestRouter(t, true, nil)
	defer cleanupOn()

	req, _ = http.NewRequest("POST", "/api/auth/demo", nil)
	w = httptest.NewRecorder()
	routerOn.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 when ENABLE_DEMO_LOGIN=true, got %d: %s", w.Code, w.Body.String())
	}
	foundCookie := false
	for _, c := range w.Result().Cookies() {
		if c.Name == SessionCookieName && c.Value != "" {
			foundCookie = true
		}
	}
	if !foundCookie {
		t.Fatalf("Expected session cookie on demo login")
	}
}

func TestBookingsRequiresAuth(t *testing.T) {
	router, _, cleanup := setupTestRouter(t, false, nil)
	defer cleanup()

	req, _ := http.NewRequest("GET", "/api/bookings", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 for unauthenticated GET /api/bookings, got %d", w.Code)
	}

	req, _ = http.NewRequest("POST", "/api/bookings", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 for unauthenticated POST /api/bookings, got %d", w.Code)
	}
}

func TestGoogleAndGitHubOAuthFlowAndAccountLinking(t *testing.T) {
	router, _, cleanup := setupTestRouter(t, false, nil)
	defer cleanup()

	// 1. Google OAuth login creates user and sets session cookie
	googleCookie, redirectLoc := completeOAuthLogin(t, router, "google")
	if googleCookie == nil || redirectLoc != "/bookings" {
		t.Fatalf("Expected session cookie and redirect to /bookings, got cookie=%v loc=%q", googleCookie, redirectLoc)
	}

	// Verify /api/auth/me returns authenticated user + provider capabilities
	req, _ := http.NewRequest("GET", "/api/auth/me", nil)
	req.AddCookie(googleCookie)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 for /api/auth/me, got %d", w.Code)
	}
	var meResp struct {
		Authenticated    bool    `json:"authenticated"`
		User             db.User `json:"user"`
		DemoLoginEnabled bool    `json:"demoLoginEnabled"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &meResp); err != nil {
		t.Fatal(err)
	}
	if !meResp.Authenticated || meResp.User.Email != "traveler@example.com" || meResp.DemoLoginEnabled {
		t.Fatalf("Unexpected /api/auth/me payload: %+v", meResp)
	}
	googleUserID := meResp.User.ID

	// 2. GitHub OAuth login with same verified email links to the exact same user ID
	ghCookie, ghLoc := completeOAuthLogin(t, router, "github")
	if ghCookie == nil || ghLoc != "/bookings" {
		t.Fatalf("Expected GitHub session cookie and /bookings redirect, got cookie=%v loc=%q", ghCookie, ghLoc)
	}

	req, _ = http.NewRequest("GET", "/api/auth/me", nil)
	req.AddCookie(ghCookie)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var ghMe struct {
		Authenticated bool    `json:"authenticated"`
		User          db.User `json:"user"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ghMe)
	if !ghMe.Authenticated || ghMe.User.ID != googleUserID {
		t.Fatalf("Expected GitHub verified email to link to Google user %s, got %+v", googleUserID, ghMe)
	}

	// 3. Logout invalidates session
	req, _ = http.NewRequest("POST", "/api/auth/logout", nil)
	req.AddCookie(googleCookie)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 for logout, got %d", w.Code)
	}

	req, _ = http.NewRequest("GET", "/api/bookings", nil)
	req.AddCookie(googleCookie)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 after logout, got %d", w.Code)
	}
}

func TestOAuthStateCSRFAndUnverifiedEmailRejected(t *testing.T) {
	profiles := &mockOAuthProfiles{
		googleSub:           "g-verified",
		googleEmail:         "victim@example.com",
		googleEmailVerified: true,
		googleName:          "Victim",
		githubID:            88888,
		githubLogin:         "attacker",
		githubName:          "Attacker",
		githubEmail:         "victim@example.com",
		githubEmailVerified: false, // unverified!
	}
	router, _, cleanup := setupTestRouter(t, false, profiles)
	defer cleanup()

	// 1. State mismatch rejected
	cbReq, _ := http.NewRequest("GET", "/api/auth/google/callback?code=abc&state=forged", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, cbReq)
	if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "auth_error=invalid_state") {
		t.Fatalf("Expected redirect with auth_error=invalid_state, got %d %q", w.Code, w.Header().Get("Location"))
	}

	// 2. Victim signs in with Google (verified)
	cookie, _ := completeOAuthLogin(t, router, "google")
	if cookie == nil {
		t.Fatal("Expected victim Google login to succeed")
	}

	// 3. Attacker tries GitHub with same email but verified=false -> rejected!
	ghCookie, ghLoc := completeOAuthLogin(t, router, "github")
	if ghCookie != nil {
		t.Fatal("Expected NO session cookie when GitHub email is unverified")
	}
	if !strings.Contains(ghLoc, "auth_error=email_unverified") {
		t.Fatalf("Expected auth_error=email_unverified redirect, got %q", ghLoc)
	}
}

func TestBookingsAPIAndUserIsolation(t *testing.T) {
	profiles := &mockOAuthProfiles{
		googleSub:           "g-alice",
		googleEmail:         "alice@example.com",
		googleEmailVerified: true,
		googleName:          "Alice",
		githubID:            555,
		githubLogin:         "bob",
		githubName:          "Bob",
		githubEmail:         "bob@example.com",
		githubEmailVerified: true,
	}
	router, _, cleanup := setupTestRouter(t, false, profiles)
	defer cleanup()

	aliceCookie, _ := completeOAuthLogin(t, router, "google")
	bobCookie, _ := completeOAuthLogin(t, router, "github")

	// 1. Alice creates a booking
	newBooking := db.Booking{
		Type:             "train",
		ConfirmationCode: "TRAIN-77",
		Carrier:          "Amtrak",
		Origin:           "NYP",
		Destination:      "BOS",
		DepartureTime:    "2026-12-10 10:00",
		ArrivalTime:      "2026-12-10 14:15",
		PassengerName:    "Alice",
		Price:            95.0,
	}
	body, _ := json.Marshal(newBooking)
	req, _ := http.NewRequest("POST", "/api/bookings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(aliceCookie)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("Expected status 201, got %d: %s", w.Code, w.Body.String())
	}
	var created db.Booking
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	// 2. Alice sees 1 booking; Bob sees 0 bookings
	req, _ = http.NewRequest("GET", "/api/bookings", nil)
	req.AddCookie(aliceCookie)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var aliceList struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &aliceList)
	if aliceList.Count != 1 {
		t.Fatalf("Expected Alice to see 1 booking, got %d", aliceList.Count)
	}

	req, _ = http.NewRequest("GET", "/api/bookings", nil)
	req.AddCookie(bobCookie)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var bobList struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bobList)
	if bobList.Count != 0 {
		t.Fatalf("Expected Bob to see 0 bookings, got %d", bobList.Count)
	}

	// 3. Bob cannot GET, PUT, or DELETE Alice's booking (404)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		var rBody *bytes.Buffer
		if method == "PUT" {
			rBody = bytes.NewBuffer(body)
		} else {
			rBody = bytes.NewBuffer(nil)
		}
		req, _ = http.NewRequest(method, "/api/bookings/"+created.ID, rBody)
		if method == "PUT" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(bobCookie)
		w = httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("Expected 404 for Bob %s on Alice's booking, got %d", method, w.Code)
		}
	}

	// 4. Test invalid booking type
	invalidBooking := db.Booking{
		Type:             db.BookingType("invalid-type"),
		ConfirmationCode: "INV-999",
		Carrier:          "Spaceship",
		Origin:           "EARTH",
		Destination:      "MARS",
		PassengerName:    "Alice",
		Price:            1000.0,
	}
	body, _ = json.Marshal(invalidBooking)
	req, _ = http.NewRequest("POST", "/api/bookings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(aliceCookie)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400 for invalid booking type, got %d: %s", w.Code, w.Body.String())
	}
}

func TestMockOAuthDisabledInProduction(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("ENABLE_MOCK_OAUTH", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("GITHUB_CLIENT_ID", "")

	cfg := OAuthConfigFromEnv()
	if cfg.Mock != nil {
		t.Fatal("Expected Mock OAuth to be disabled when ENV=production")
	}
	if cfg.Google != nil || cfg.GitHub != nil {
		t.Fatal("Expected no mock provider configs when ENV=production")
	}
}

func TestMockOAuthEndToEndFlow(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Setenv("ENABLE_MOCK_OAUTH", "true")
	t.Setenv("APP_BASE_URL", "http://localhost:8080")

	cfg := OAuthConfigFromEnv()
	if cfg.Mock == nil || cfg.Google == nil || cfg.GitHub == nil {
		t.Fatal("Expected mock OAuth config to be enabled in development")
	}

	tempDir := t.TempDir()
	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "db"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "db", "schema.sql"), schemaData, 0644); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("TURSO_DATABASE_URL") == "" && os.Getenv("LIBSQL_URL") == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso DB API test")
	}
	database, err := db.New(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	valkeyURL, stopValkey := testvalkey.Start(t)
	defer stopValkey()
	valkeyStore, err := session.NewValkeyStore(valkeyURL)
	if err != nil {
		t.Fatal(err)
	}
	defer valkeyStore.Close()

	gin.SetMode(gin.TestMode)
	handler := &API{
		DB:       database,
		Sessions: valkeyStore,
		OAuth:    cfg,
	}
	router := gin.New()
	router.GET("/api/auth/google", handler.OAuthStartProvider("google"))
	router.GET("/api/auth/google/callback", handler.OAuthCallbackProvider("google"))
	router.GET("/api/auth/mock/google/authorize", handler.MockOAuthAuthorize("google"))
	router.POST("/api/auth/mock/google/approve", handler.MockOAuthApprove("google"))
	router.GET("/api/auth/me", handler.Me)

	// 1. Start OAuth -> redirects to local HTML consent screen
	req, _ := http.NewRequest("GET", "/api/auth/google?next=/bookings", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("Expected 302, got %d", w.Code)
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Path != "/api/auth/mock/google/authorize" {
		t.Fatalf("Expected redirect to /api/auth/mock/google/authorize, got %q", w.Header().Get("Location"))
	}
	var stateCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == OAuthStateCookieName {
			stateCookie = c
		}
	}
	if stateCookie == nil {
		t.Fatal("Expected state cookie")
	}

	// 2. Render HTML consent screen
	authzReq, _ := http.NewRequest("GET", loc.RequestURI(), nil)
	authzW := httptest.NewRecorder()
	router.ServeHTTP(authzW, authzReq)
	if authzW.Code != http.StatusOK || !strings.Contains(authzW.Body.String(), "Mock Google OAuth") {
		t.Fatalf("Expected mock HTML consent page, got %d", authzW.Code)
	}

	// 3. Submit approval form -> redirects to callback with code + state
	form := url.Values{}
	form.Set("state", loc.Query().Get("state"))
	form.Set("redirect_uri", loc.Query().Get("redirect_uri"))
	form.Set("code_challenge", loc.Query().Get("code_challenge"))
	form.Set("name", "Alex Rivers")
	form.Set("email", "alex@travelapp.demo")
	form.Set("provider_user_id", "100001")
	form.Set("email_verified", "true")

	approveReq, _ := http.NewRequest("POST", "/api/auth/mock/google/approve", strings.NewReader(form.Encode()))
	approveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	approveW := httptest.NewRecorder()
	router.ServeHTTP(approveW, approveReq)
	if approveW.Code != http.StatusFound {
		t.Fatalf("Expected 302 from approve, got %d", approveW.Code)
	}
	cbURL, err := url.Parse(approveW.Header().Get("Location"))
	if err != nil || cbURL.Path != "/api/auth/google/callback" {
		t.Fatalf("Expected redirect to /api/auth/google/callback, got %q", approveW.Header().Get("Location"))
	}

	// 4. Complete callback -> sets session cookie & redirects to /bookings
	cbReq, _ := http.NewRequest("GET", cbURL.RequestURI(), nil)
	cbReq.AddCookie(stateCookie)
	cbW := httptest.NewRecorder()
	router.ServeHTTP(cbW, cbReq)
	if cbW.Code != http.StatusFound || cbW.Header().Get("Location") != "/bookings" {
		t.Fatalf("Expected redirect to /bookings, got %d %q", cbW.Code, cbW.Header().Get("Location"))
	}

	var sessionCookie *http.Cookie
	for _, c := range cbW.Result().Cookies() {
		if c.Name == SessionCookieName && c.Value != "" {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatal("Expected travel_session cookie from mock OAuth callback")
	}

	// 5. /api/auth/me confirms signed-in user
	meReq, _ := http.NewRequest("GET", "/api/auth/me", nil)
	meReq.AddCookie(sessionCookie)
	meW := httptest.NewRecorder()
	router.ServeHTTP(meW, meReq)
	if meW.Code != http.StatusOK || !strings.Contains(meW.Body.String(), `"email":"alex@travelapp.demo"`) {
		t.Fatalf("Expected authenticated alex@travelapp.demo, got %d: %s", meW.Code, meW.Body.String())
	}
}

func TestMockOAuth4xxCredentialsErrorsBlockLogin(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Setenv("ENABLE_MOCK_OAUTH", "true")
	t.Setenv("APP_BASE_URL", "http://localhost:8080")

	cfg := OAuthConfigFromEnv()
	tempDir := t.TempDir()
	schemaData, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tempDir, "db"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "db", "schema.sql"), schemaData, 0644); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("TURSO_DATABASE_URL") == "" && os.Getenv("LIBSQL_URL") == "" {
		t.Skip("TURSO_DATABASE_URL not set; skipping Turso DB API test")
	}
	database, err := db.New(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	valkeyURL, stopValkey := testvalkey.Start(t)
	defer stopValkey()
	valkeyStore, err := session.NewValkeyStore(valkeyURL)
	if err != nil {
		t.Fatal(err)
	}
	defer valkeyStore.Close()

	gin.SetMode(gin.TestMode)
	handler := &API{
		DB:       database,
		Sessions: valkeyStore,
		OAuth:    cfg,
	}
	router := gin.New()
	router.GET("/api/auth/google", handler.OAuthStartProvider("google"))
	router.GET("/api/auth/google/callback", handler.OAuthCallbackProvider("google"))
	router.GET("/api/auth/mock/google/authorize", handler.MockOAuthAuthorize("google"))
	router.POST("/api/auth/mock/google/approve", handler.MockOAuthApprove("google"))
	router.GET("/api/auth/github", handler.OAuthStartProvider("github"))
	router.GET("/api/auth/github/callback", handler.OAuthCallbackProvider("github"))
	router.GET("/api/auth/mock/github/authorize", handler.MockOAuthAuthorize("github"))
	router.POST("/api/auth/mock/github/approve", handler.MockOAuthApprove("github"))

	cases := []struct {
		name          string
		provider      string
		simulateError string
	}{
		{name: "google_401_invalid_client", provider: "google", simulateError: "token:401:invalid_client"},
		{name: "google_400_invalid_grant", provider: "google", simulateError: "token:400:invalid_grant"},
		{name: "github_403_userinfo", provider: "github", simulateError: "userinfo:403:invalid_token"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest("GET", "/api/auth/"+tc.provider+"?next=/bookings", nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusFound {
				t.Fatalf("Expected 302 from start, got %d", w.Code)
			}
			loc, err := url.Parse(w.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			var stateCookie *http.Cookie
			for _, c := range w.Result().Cookies() {
				if c.Name == OAuthStateCookieName {
					stateCookie = c
				}
			}
			if stateCookie == nil {
				t.Fatal("Expected state cookie")
			}

			form := url.Values{}
			form.Set("state", loc.Query().Get("state"))
			form.Set("redirect_uri", loc.Query().Get("redirect_uri"))
			form.Set("code_challenge", loc.Query().Get("code_challenge"))
			form.Set("name", "Alex Rivers")
			form.Set("email", "alex@travelapp.demo")
			form.Set("provider_user_id", "100001")
			form.Set("email_verified", "true")
			form.Set("simulate_error", tc.simulateError)

			approveReq, _ := http.NewRequest("POST", "/api/auth/mock/"+tc.provider+"/approve", strings.NewReader(form.Encode()))
			approveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			approveW := httptest.NewRecorder()
			router.ServeHTTP(approveW, approveReq)
			if approveW.Code != http.StatusFound {
				t.Fatalf("Expected 302 from approve, got %d", approveW.Code)
			}
			cbURL, err := url.Parse(approveW.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}

			cbReq, _ := http.NewRequest("GET", cbURL.RequestURI(), nil)
			cbReq.AddCookie(stateCookie)
			cbW := httptest.NewRecorder()
			router.ServeHTTP(cbW, cbReq)
			if cbW.Code != http.StatusFound {
				t.Fatalf("Expected 302 from callback, got %d", cbW.Code)
			}
			if !strings.Contains(cbW.Header().Get("Location"), "auth_error=oauth_credentials_error") {
				t.Fatalf("Expected auth_error=oauth_credentials_error, got %q", cbW.Header().Get("Location"))
			}
			for _, c := range cbW.Result().Cookies() {
				if c.Name == SessionCookieName && c.Value != "" {
					t.Fatalf("Expected no session cookie on 4xx OAuth error, got %q", c.Value)
				}
			}
		})
	}
}

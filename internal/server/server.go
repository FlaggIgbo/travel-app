package server

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"travel-app/internal/api"
	"travel-app/internal/db"
	"travel-app/internal/flightclaw"
	"travel-app/internal/llm"
	"travel-app/internal/session"
	"travel-app/internal/storage"
	"travel-app/internal/telemetry"
)

// Run starts the Travel App backend web server.
func Run() {
	loadDotEnv(".env")

	// Initialize Axiom telemetry early so startup fatals are flushed before exit.
	axiomClient := telemetry.InitFromEnv()
	defer axiomClient.Close()

	host := flag.String("host", "0.0.0.0", "Server host")
	port := flag.String("port", "8080", "Server port")
	flag.Parse()

	portFlagSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "port" {
			portFlagSet = true
		}
	})
	if !portFlagSet {
		if envPort := os.Getenv("PORT"); envPort != "" {
			*port = envPort
		}
	}

	// Connect to SQLite database
	database, err := db.New(".")
	if err != nil {
		telemetry.Fatal("Could not connect to database: ", err)
	}
	defer database.Close()
	llm.SetUsageRecorder(database)

	// Initialize Valkey session store (e.g. Aiven for Valkey via VALKEY_URL)
	valkeyURL := strings.TrimSpace(os.Getenv("VALKEY_URL"))
	if valkeyURL == "" {
		valkeyURL = "valkey://127.0.0.1:6379"
	}
	sessionStore, err := session.NewValkeyStore(valkeyURL)
	if err != nil {
		telemetry.Fatal("Could not connect to Valkey session store (set VALKEY_URL): ", err)
	}
	defer sessionStore.Close()

	// Load Google & GitHub OAuth configuration (+ optional ENABLE_DEMO_LOGIN bypass)
	oauthConfig := api.OAuthConfigFromEnv()

	// Initialize Gin router
	gin.SetMode(gin.ReleaseMode)
	router := gin.Default()
	router.Use(axiomClient.GinMiddleware())

	// Build LLM gateway once at startup and inject into API struct
	llmGateway := llm.NewGateway(llm.WithUsageRecorder(database))
	llm.SetDefaultGateway(llmGateway)

	// Setup API endpoints
	fcClient := flightclaw.NewClient(os.Getenv("FLIGHTCLAW_MCP_URL"), nil)
	objectStore := storage.NewClient(storage.ConfigFromEnv("."))
	apiHandler := &api.API{
		DB:         database,
		Sessions:   sessionStore,
		Counters:   sessionStore,
		KV:         sessionStore,
		OAuth:      oauthConfig,
		FlightClaw: fcClient,
		Storage:    objectStore,
		Gateway:    llmGateway,
	}

	// Public endpoints (Flight Search, Travel Data Lookup & OAuth Auth)
	router.GET("/healthz", api.Healthz)
	router.POST("/api/telemetry", apiHandler.RateLimitTelemetry(), apiHandler.ClientTelemetry)
	router.POST("/api/llm/flights/search", apiHandler.RateLimitLLMSearch(), apiHandler.LLMFlightSearch)
	router.POST("/api/llm/scenarios/search", apiHandler.RateLimitScenarioSearch(), apiHandler.LLMScenarioSearch)
	router.GET("/api/flights/lookup", apiHandler.RateLimitFlightLookup(), apiHandler.LookupFlight)
	router.GET("/api/airports/search", apiHandler.SearchAirports)
	router.GET("/api/airports/city/:code", apiHandler.CityAirports)
	router.GET("/api/auth/google", apiHandler.OAuthStartProvider("google"))
	router.GET("/api/auth/google/callback", apiHandler.OAuthCallbackProvider("google"))
	router.GET("/api/auth/github", apiHandler.OAuthStartProvider("github"))
	router.GET("/api/auth/github/callback", apiHandler.OAuthCallbackProvider("github"))
	router.GET("/api/auth/flightclaw", apiHandler.FlightClawStart)
	router.GET("/api/auth/flightclaw/callback", apiHandler.FlightClawCallback)
	router.GET("/api/auth/flightclaw/status", apiHandler.FlightClawStatus)
	router.POST("/api/auth/flightclaw/disconnect", apiHandler.FlightClawDisconnect)
	router.POST("/api/flightclaw/checkout", apiHandler.FlightClawCreateCheckout)
	if oauthConfig.Mock != nil {
		router.GET("/api/auth/mock/google/authorize", apiHandler.MockOAuthAuthorize("google"))
		router.POST("/api/auth/mock/google/approve", apiHandler.MockOAuthApprove("google"))
		router.GET("/api/auth/mock/github/authorize", apiHandler.MockOAuthAuthorize("github"))
		router.POST("/api/auth/mock/github/approve", apiHandler.MockOAuthApprove("github"))
	}
	router.POST("/api/auth/demo", apiHandler.DemoLogin)
	router.POST("/api/auth/logout", apiHandler.Logout)
	router.GET("/api/auth/me", apiHandler.Me)
	router.GET("/api/loyalty/programs", apiHandler.ListLoyaltyPrograms)
	router.GET("/api/cards/catalog", apiHandler.ListCreditCardCatalog)

	// Protected Profile Loyalty & Cards API
	profileGroup := router.Group("/api/profile", apiHandler.RequireAuth())
	profileGroup.GET("/loyalty", apiHandler.ListUserLoyalty)
	profileGroup.POST("/loyalty", apiHandler.UpsertUserLoyalty)
	profileGroup.DELETE("/loyalty/:id", apiHandler.DeleteUserLoyalty)
	profileGroup.GET("/cards", apiHandler.ListUserCards)
	profileGroup.POST("/cards", apiHandler.UpsertUserCard)
	profileGroup.DELETE("/cards/:id", apiHandler.DeleteUserCard)

	// Protected Bookings API (scoped to the authenticated user)
	bookingsGroup := router.Group("/api/bookings", apiHandler.RequireAuth())
	bookingsGroup.GET("", apiHandler.ListBookings)
	bookingsGroup.GET("/benefits", apiHandler.PreviewBookingBenefits)
	bookingsGroup.POST("/parse-confirmation", apiHandler.RateLimitParseConfirmation(), apiHandler.ParseConfirmationPDF)
	bookingsGroup.GET("/:id/confirmation-pdf", apiHandler.GetBookingConfirmationPDF)
	bookingsGroup.GET("/:id", apiHandler.GetBooking)
	bookingsGroup.POST("", apiHandler.CreateBooking)
	bookingsGroup.PUT("/:id", apiHandler.UpdateBooking)
	bookingsGroup.DELETE("/:id", apiHandler.DeleteBooking)

	// Protected Trips API (scoped to the authenticated user)
	tripsGroup := router.Group("/api/trips", apiHandler.RequireAuth())
	tripsGroup.GET("", apiHandler.ListTrips)
	tripsGroup.POST("/regroup", apiHandler.RegroupTrips)
	tripsGroup.PATCH("/:id", apiHandler.UpdateTrip)
	tripsGroup.POST("/:id/merge", apiHandler.MergeTrips)
	tripsGroup.POST("/:id/split", apiHandler.SplitTrip)
	tripsGroup.POST("/:id/assign", apiHandler.AssignBookingToTrip)
	tripsGroup.GET("/:id/timeline", apiHandler.GetTripTimeline)
	tripsGroup.POST("/:id/covered-nights", apiHandler.MarkTripNightCovered)
	tripsGroup.DELETE("/:id/covered-nights/:date", apiHandler.UnmarkTripNightCovered)

	// Serve static frontend files if built
	buildFolder := filepath.Join(".", "build")
	if _, err := os.Stat(buildFolder); err == nil {
		router.Use(static.Serve("/", static.LocalFile(buildFolder, true)))
		router.NoRoute(func(c *gin.Context) {
			c.File(filepath.Join(buildFolder, "index.html"))
		})
	} else {
		router.GET("/", func(c *gin.Context) {
			c.String(200, "Travel App API is running. Run 'npm run build' to see the frontend.")
		})
	}

	address := fmt.Sprintf("%s:%s", *host, *port)
	srv := &http.Server{
		Addr:    address,
		Handler: router,
	}

	quitCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		fmt.Printf("Travel App server running at http://%s\n", address)
		telemetry.Log("info", "server.started", map[string]any{
			"address": address,
		})
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			telemetry.Fatal("Server failed to run: ", err)
		}
	}()

	<-quitCtx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("Server shutdown error: %v", err)
		telemetry.Log("error", "server.shutdown_error", map[string]any{
			"error": err.Error(),
		})
	}
}

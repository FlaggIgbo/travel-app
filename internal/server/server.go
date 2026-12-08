package server

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"travel-app/internal/api"
	"travel-app/internal/db"
	"travel-app/internal/session"
)

// Run starts the Travel App backend web server.
func Run() {
	loadDotEnv(".env")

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
		log.Fatal("Could not connect to database:", err)
	}
	defer database.Close()

	// Initialize session store:
	//   - Default (SESSION_STORE=cookie): stateless HMAC-SHA256 signed cookies
	//   - SESSION_STORE=memcached (or MEMCACHED_ADDR set): Memcached store
	var sessionStore session.Store
	storeMode := strings.ToLower(strings.TrimSpace(os.Getenv("SESSION_STORE")))
	memcachedAddr := strings.TrimSpace(os.Getenv("MEMCACHED_ADDR"))
	if storeMode == "memcached" || (storeMode == "" && memcachedAddr != "") {
		if memcachedAddr == "" {
			memcachedAddr = "127.0.0.1:11211"
		}
		sessionStore = session.NewMemcachedStore(memcachedAddr)
	} else {
		sessionSecret := strings.TrimSpace(os.Getenv("SESSION_SECRET"))
		if sessionSecret == "" {
			log.Println("Warning: SESSION_SECRET is not set; using ephemeral key (sessions will reset on restart)")
		}
		sessionStore = session.NewSignedCookieStore(sessionSecret)
	}

	// Load Google & GitHub OAuth configuration (+ optional ENABLE_DEMO_LOGIN bypass)
	oauthConfig := api.OAuthConfigFromEnv()

	// Initialize Gin router
	gin.SetMode(gin.ReleaseMode)
	router := gin.Default()

	// Setup API endpoints
	apiHandler := &api.API{
		DB:       database,
		Sessions: sessionStore,
		OAuth:    oauthConfig,
	}

	// Public endpoints (Flight Search, Travel Data Lookup & OAuth Auth)
	router.POST("/api/llm/flights/search", apiHandler.LLMFlightSearch)
	router.GET("/api/flights/lookup", apiHandler.LookupFlight)
	router.GET("/api/airports/city/:code", apiHandler.CityAirports)
	router.GET("/api/auth/google", apiHandler.OAuthStartProvider("google"))
	router.GET("/api/auth/google/callback", apiHandler.OAuthCallbackProvider("google"))
	router.GET("/api/auth/github", apiHandler.OAuthStartProvider("github"))
	router.GET("/api/auth/github/callback", apiHandler.OAuthCallbackProvider("github"))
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
	bookingsGroup.GET("/:id", apiHandler.GetBooking)
	bookingsGroup.POST("", apiHandler.CreateBooking)
	bookingsGroup.PUT("/:id", apiHandler.UpdateBooking)
	bookingsGroup.DELETE("/:id", apiHandler.DeleteBooking)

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
	fmt.Printf("Travel App server running at http://%s\n", address)
	if err := router.Run(address); err != nil {
		log.Fatal("Server failed to run:", err)
	}
}

package server

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"travel-app/internal/api"
	"travel-app/internal/db"
	"travel-app/internal/session"
)

// Run starts the Travel App backend web server.
func Run() {
	host := flag.String("host", "0.0.0.0", "Server host")
	port := flag.String("port", "8080", "Server port")
	flag.Parse()

	if envPort := os.Getenv("PORT"); envPort != "" {
		*port = envPort
	}

	// Connect to SQLite database
	database, err := db.New(".")
	if err != nil {
		log.Fatal("Could not connect to database:", err)
	}
	defer database.Close()

	// Initialize Memcached session store
	memcachedAddr := os.Getenv("MEMCACHED_ADDR")
	if memcachedAddr == "" {
		memcachedAddr = "127.0.0.1:11211"
	}
	sessionStore := session.NewMemcachedStore(memcachedAddr)

	// Initialize Gin router
	gin.SetMode(gin.ReleaseMode)
	router := gin.Default()

	// Setup API endpoints
	apiHandler := &api.API{DB: database, Sessions: sessionStore}

	// Public endpoints (Flight Search & Auth)
	router.POST("/api/llm/flights/search", apiHandler.LLMFlightSearch)
	router.POST("/api/auth/register", apiHandler.Register)
	router.POST("/api/auth/login", apiHandler.Login)
	router.POST("/api/auth/logout", apiHandler.Logout)
	router.GET("/api/auth/me", apiHandler.Me)

	// Protected Bookings API (only Manage Bookings requires authentication)
	bookingsGroup := router.Group("/api/bookings", apiHandler.RequireAuth())
	bookingsGroup.GET("", apiHandler.ListBookings)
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

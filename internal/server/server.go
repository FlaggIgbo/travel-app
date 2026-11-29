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

	// Initialize Gin router
	gin.SetMode(gin.ReleaseMode)
	router := gin.Default()

	// Setup API endpoints
	apiHandler := &api.API{DB: database}

	// LLM Flight Search endpoint
	router.POST("/api/llm/flights/search", apiHandler.LLMFlightSearch)

	// Unified Bookings API (Flights, Trains, Buses, Hotels, Homestays/Airbnbs)
	router.GET("/api/bookings", apiHandler.ListBookings)
	router.GET("/api/bookings/:id", apiHandler.GetBooking)
	router.POST("/api/bookings", apiHandler.CreateBooking)
	router.PUT("/api/bookings/:id", apiHandler.UpdateBooking)
	router.DELETE("/api/bookings/:id", apiHandler.DeleteBooking)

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

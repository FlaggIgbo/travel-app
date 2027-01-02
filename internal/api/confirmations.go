package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"travel-app/internal/db"
	"travel-app/internal/llm"
	"travel-app/internal/telemetry"
)

const maxConfirmationPDFBytes = 15 << 20 // 15 MB

var reSafeFilename = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func sanitizePDFFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == "/" {
		return "confirmation.pdf"
	}
	clean := reSafeFilename.ReplaceAllString(base, "_")
	if !strings.HasSuffix(strings.ToLower(clean), ".pdf") {
		clean += ".pdf"
	}
	if len(clean) > 100 {
		clean = clean[len(clean)-100:]
	}
	return clean
}

// ParseConfirmationPDF handles POST /api/bookings/parse-confirmation.
// Uploads the confirmation PDF to Cloudflare R2 / MinIO (with local dev fallback),
// extracts structured booking fields via LLM (Gemini/OpenAI) or built-in PDF parser,
// and optionally creates the booking immediately when autoCreate=true.
func (a *API) ParseConfirmationPDF(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "PDF file is required (multipart field 'file')"})
		return
	}
	if fileHeader.Size > maxConfirmationPDFBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Confirmation PDF exceeds 15 MB limit"})
		return
	}

	f, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to open uploaded file"})
		return
	}
	defer f.Close()

	pdfBytes, err := io.ReadAll(io.LimitReader(f, maxConfirmationPDFBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to read uploaded file"})
		return
	}
	if len(pdfBytes) > maxConfirmationPDFBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Confirmation PDF exceeds 15 MB limit"})
		return
	}
	if len(pdfBytes) < 5 || string(pdfBytes[:5]) != "%PDF-" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Uploaded file is not a valid PDF"})
		return
	}

	originalName := filepath.Base(strings.TrimSpace(fileHeader.Filename))
	if originalName == "" {
		originalName = "confirmation.pdf"
	}
	safeName := sanitizePDFFilename(originalName)
	objectKey := fmt.Sprintf("users/%s/confirmations/%s-%s", user.ID, uuid.New().String(), safeName)

	storageProvider := "none"
	storageBucket := ""
	if a.Storage != nil {
		if err := a.Storage.PutObject(c.Request.Context(), objectKey, "application/pdf", pdfBytes); err != nil {
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to store confirmation PDF: " + err.Error()})
			return
		}
		storageProvider = a.Storage.Provider()
		storageBucket = a.Storage.Bucket()
	} else {
		objectKey = ""
	}

	// Attribute LLM token usage/cost for this parse to the user's confirmation-import session.
	parseCtx := llm.WithGateway(llm.WithChatSessionID(c.Request.Context(), "confirmation-import:"+user.ID), a.gateway())
	parsed, err := llm.ParseConfirmationPDF(parseCtx, pdfBytes, originalName)
	if err != nil {
		a.deleteStoredConfirmationPDF(c.Request.Context(), user.ID, "", objectKey)
		_ = c.Error(err)
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "Failed to parse confirmation PDF: " + err.Error()})
		return
	}
	if parsed.PassengerName == "" && user.Name != "" {
		parsed.PassengerName = user.Name
	}

	autoCreate := strings.EqualFold(strings.TrimSpace(c.PostForm("autoCreate")), "true") ||
		strings.EqualFold(strings.TrimSpace(c.Query("autoCreate")), "true")

	resp := gin.H{
		"parsed":              parsed,
		"confirmationPdfKey":  objectKey,
		"confirmationPdfName": originalName,
		"storageProvider":     storageProvider,
		"storageBucket":       storageBucket,
		"parserEngine":        parsed.ParserEngine,
	}

	if autoCreate {
		if parsed.Origin == "" || parsed.Destination == "" {
			a.deleteStoredConfirmationPDF(c.Request.Context(), user.ID, "", objectKey)
			c.JSON(http.StatusUnprocessableEntity, gin.H{
				"error":  "Could not extract origin and destination automatically; please review and fill in the form.",
				"parsed": parsed,
			})
			return
		}
		newBooking := db.Booking{
			Type:                db.BookingType(parsed.Type),
			TripType:            parsed.TripType,
			ConfirmationCode:    parsed.ConfirmationCode,
			Carrier:             parsed.Carrier,
			VehicleNumber:       parsed.VehicleNumber,
			Origin:              parsed.Origin,
			OriginName:          parsed.OriginName,
			Destination:         parsed.Destination,
			DestinationName:     parsed.DestinationName,
			DepartureTime:       parsed.DepartureTime,
			ArrivalTime:         parsed.ArrivalTime,
			Seat:                parsed.Seat,
			CabinClass:          parsed.CabinClass,
			BookingClass:        parsed.BookingClass,
			PassengerName:       parsed.PassengerName,
			Price:               parsed.Price,
			Currency:            parsed.Currency,
			Status:              parsed.Status,
			Notes:               parsed.Notes,
			ConfirmationPDFKey:  objectKey,
			ConfirmationPDFName: originalName,
		}
		normalizeBookingTimestamps(&newBooking)
		created, err := a.DB.CreateBooking(user.ID, newBooking)
		if err != nil {
			a.deleteStoredConfirmationPDF(c.Request.Context(), user.ID, "", objectKey)
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Parsed PDF but failed to save booking: " + err.Error()})
			return
		}
		_ = a.RecomputeUserTrips(user.ID)
		if refreshed, err := a.DB.GetBooking(user.ID, created.ID); err == nil && refreshed != nil {
			created = refreshed
		}
		resp["booking"] = a.enrichBooking(user.ID, *created, nil, nil)
		c.JSON(http.StatusCreated, resp)
		return
	}

	c.JSON(http.StatusOK, resp)
}

// GetBookingConfirmationPDF handles GET /api/bookings/:id/confirmation-pdf.
// Streams the stored confirmation PDF for an authenticated user's booking from R2/MinIO.
func (a *API) GetBookingConfirmationPDF(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	if a.Storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Object storage is not configured"})
		return
	}

	id := c.Param("id")
	booking, err := a.DB.GetBooking(user.ID, id)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error: " + err.Error()})
		return
	}
	if booking == nil || strings.TrimSpace(booking.ConfirmationPDFKey) == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Confirmation PDF not found for this booking"})
		return
	}
	expectedPrefix := "users/" + user.ID + "/"
	if !strings.HasPrefix(strings.TrimLeft(strings.TrimSpace(booking.ConfirmationPDFKey), "/"), expectedPrefix) {
		telemetry.Log("warn", "confirmation_pdf.owner_prefix_mismatch", map[string]any{
			"bookingId": booking.ID,
			"userId":    user.ID,
		})
		c.JSON(http.StatusNotFound, gin.H{"error": "Confirmation PDF not found for this booking"})
		return
	}

	data, contentType, err := a.Storage.GetObject(c.Request.Context(), booking.ConfirmationPDFKey)
	if err != nil {
		isNotFound := errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "HTTP 404")
		level := "error"
		if isNotFound {
			// A missing file on disk/storage is a 404, not a server crash.
			level = "warn"
		} else {
			_ = c.Error(err)
		}
		telemetry.Log(level, "confirmation_pdf.get_failed", map[string]any{
			"bookingId": booking.ID,
			"key":       booking.ConfirmationPDFKey,
			"error":     err.Error(),
		})
		switch {
		case isNotFound:
			c.JSON(http.StatusNotFound, gin.H{"error": "Stored confirmation PDF not found"})
		case strings.Contains(err.Error(), "not configured"):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Object storage is not configured"})
		default:
			c.JSON(http.StatusBadGateway, gin.H{"error": "Stored confirmation PDF could not be retrieved"})
		}
		return
	}

	filename := sanitizePDFFilename(booking.ConfirmationPDFName)
	c.Header("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, filename))
	c.Data(http.StatusOK, contentType, data)
}

func (a *API) deleteStoredConfirmationPDF(ctx context.Context, userID, bookingID, pdfKey string) {
	if a.Storage == nil {
		return
	}
	cleanKey := strings.TrimLeft(strings.TrimSpace(pdfKey), "/")
	if cleanKey == "" {
		return
	}
	expectedPrefix := "users/" + userID + "/"
	if !strings.HasPrefix(cleanKey, expectedPrefix) {
		telemetry.Log("warn", "confirmation_pdf.delete_owner_prefix_mismatch", map[string]any{
			"bookingId": bookingID,
			"userId":    userID,
		})
		return
	}
	if err := a.Storage.DeleteObject(ctx, cleanKey); err != nil {
		telemetry.Log("warn", "confirmation_pdf.delete_failed", map[string]any{
			"bookingId": bookingID,
			"userId":    userID,
			"key":       cleanKey,
			"error":     err.Error(),
		})
	}
}

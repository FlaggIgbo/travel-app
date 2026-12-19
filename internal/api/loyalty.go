package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"travel-app/internal/db"
	"travel-app/internal/traveldata"

	"github.com/gin-gonic/gin"
)

// ListLoyaltyPrograms handles GET /api/loyalty/programs (public catalog of supported airline tiers).
func (a *API) ListLoyaltyPrograms(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"programs": traveldata.ListLoyaltyPrograms(),
	})
}

// ListUserLoyalty handles GET /api/profile/loyalty (requires auth).
func (a *API) ListUserLoyalty(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	statuses, err := a.DB.ListLoyaltyStatuses(user.ID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load loyalty statuses: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"statuses": statuses})
}

// UpsertUserLoyalty handles POST /api/profile/loyalty (requires auth).
func (a *API) UpsertUserLoyalty(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	var req struct {
		AirlineCode  string `json:"airlineCode" binding:"required"`
		Tier         string `json:"tier" binding:"required"`
		MemberNumber string `json:"memberNumber"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "airlineCode and tier are required"})
		return
	}

	prog, tierOpt, valid := traveldata.NormalizeLoyaltyProgram(req.AirlineCode, req.Tier)
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported airline or loyalty tier"})
		return
	}

	saved, err := a.DB.UpsertLoyaltyStatus(user.ID, db.LoyaltyStatus{
		AirlineCode:  prog.AirlineCode,
		AirlineName:  prog.AirlineName,
		ProgramName:  prog.ProgramName,
		Tier:         tierOpt.Tier,
		Alliance:     prog.Alliance,
		AllianceTier: tierOpt.AllianceTier,
		MemberNumber: strings.TrimSpace(req.MemberNumber),
	})
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save loyalty status: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": saved})
}

// DeleteUserLoyalty handles DELETE /api/profile/loyalty/:id (requires auth).
func (a *API) DeleteUserLoyalty(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	id := c.Param("id")
	if err := a.DB.DeleteLoyaltyStatus(user.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Loyalty status not found"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete loyalty status: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"deleted": id})
}

// PreviewBookingBenefits handles GET /api/bookings/benefits (requires auth).
// Computes benefits for a prospective flight reservation from carrier, booking class,
// optional per-booking loyaltyOverride, and the user's saved profile loyalty statuses.
func (a *API) PreviewBookingBenefits(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	statuses, err := a.DB.ListLoyaltyStatuses(user.ID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load loyalty statuses: " + err.Error()})
		return
	}

	benefits := traveldata.ResolveFlightBenefits(
		c.Query("carrier"),
		c.Query("vehicleNumber"),
		c.Query("cabinClass"),
		c.Query("bookingClass"),
		c.Query("loyaltyOverride"),
		statuses,
	)

	c.JSON(http.StatusOK, gin.H{"benefits": benefits})
}

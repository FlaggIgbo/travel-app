package api

import (
	"database/sql"
	"errors"
	"net/http"

	"travel-app/internal/db"
	"travel-app/internal/traveldata"

	"github.com/gin-gonic/gin"
)

// ListCreditCardCatalog handles GET /api/cards/catalog (public catalog of supported travel credit cards).
func (a *API) ListCreditCardCatalog(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"cards": traveldata.ListCreditCards(),
	})
}

// ListUserCards handles GET /api/profile/cards (requires auth).
func (a *API) ListUserCards(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	cards, err := a.DB.ListPaymentCards(user.ID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load payment cards: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"cards": cards})
}

// UpsertUserCard handles POST /api/profile/cards (requires auth).
func (a *API) UpsertUserCard(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	var req struct {
		CardSlug  string `json:"cardSlug" binding:"required"`
		IsDefault bool   `json:"isDefault"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cardSlug is required"})
		return
	}

	spec, ok := traveldata.LookupCreditCard(req.CardSlug)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported credit card"})
		return
	}

	saved, err := a.DB.UpsertPaymentCard(user.ID, db.PaymentCard{
		CardSlug:  spec.Slug,
		CardName:  spec.Name,
		Issuer:    spec.Issuer,
		IsDefault: req.IsDefault,
	})
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save payment card: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"card": saved})
}

// DeleteUserCard handles DELETE /api/profile/cards/:id (requires auth).
func (a *API) DeleteUserCard(c *gin.Context) {
	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	id := c.Param("id")
	if err := a.DB.DeletePaymentCard(user.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Payment card not found"})
			return
		}
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete payment card: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"deleted": id})
}

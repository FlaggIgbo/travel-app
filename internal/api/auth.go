package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
)

const (
	SessionCookieName = "travel_session"
	sessionTTL        = 7 * 24 * time.Hour
)

type registerRequest struct {
	Name  string `json:"name" binding:"required"`
	Email string `json:"email" binding:"required"`
}

type loginRequest struct {
	Email string `json:"email" binding:"required"`
}

// setSessionCookie writes (or deletes when maxAge < 0) an HttpOnly session cookie.
func setSessionCookie(c *gin.Context, sessionID string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(SessionCookieName, sessionID, maxAge, "/", "", false, true)
}

// Register handles POST /api/auth/register
func (a *API) Register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Name and email are required"})
		return
	}

	name := strings.TrimSpace(req.Name)
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if name == "" || !strings.Contains(email, "@") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Please provide a valid name and email address"})
		return
	}

	user, err := a.DB.CreateUser(email, name)
	if err != nil {
		if errors.Is(err, db.ErrUserExists) {
			c.JSON(http.StatusConflict, gin.H{"error": "An account with this email already exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create account"})
		return
	}

	sessionID, err := a.Sessions.Create(user.ID, sessionTTL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to start session"})
		return
	}

	setSessionCookie(c, sessionID, int(sessionTTL.Seconds()))
	c.JSON(http.StatusCreated, gin.H{"user": user})
}

// Login handles POST /api/auth/login
func (a *API) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Email is required"})
		return
	}

	user, err := a.DB.GetUserByEmail(req.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Authentication lookup failed"})
		return
	}
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "No account found for that email"})
		return
	}

	sessionID, err := a.Sessions.Create(user.ID, sessionTTL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create session"})
		return
	}

	setSessionCookie(c, sessionID, int(sessionTTL.Seconds()))
	c.JSON(http.StatusOK, gin.H{"user": user})
}

// Logout handles POST /api/auth/logout
func (a *API) Logout(c *gin.Context) {
	if sessionID, err := c.Cookie(SessionCookieName); err == nil && sessionID != "" {
		_ = a.Sessions.Delete(sessionID)
	}
	setSessionCookie(c, "", -1)
	c.JSON(http.StatusOK, gin.H{"message": "Logged out"})
}

func (a *API) resolveSessionUser(c *gin.Context) (*db.User, error) {
	sessionID, err := c.Cookie(SessionCookieName)
	if err != nil || sessionID == "" {
		return nil, nil
	}

	userID, err := a.Sessions.GetUserID(sessionID)
	if err != nil || userID == "" {
		return nil, err
	}

	user, err := a.DB.GetUserByID(userID)
	if err != nil || user == nil {
		return nil, err
	}

	return user, nil
}

// Me handles GET /api/auth/me
func (a *API) Me(c *gin.Context) {
	user, err := a.resolveSessionUser(c)
	if err != nil || user == nil {
		setSessionCookie(c, "", -1)
		c.JSON(http.StatusOK, gin.H{"authenticated": false, "user": nil})
		return
	}

	c.JSON(http.StatusOK, gin.H{"authenticated": true, "user": user})
}

// RequireAuth protects endpoints that require an authenticated user session.
func (a *API) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, err := a.resolveSessionUser(c)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify session"})
			return
		}
		if user == nil {
			setSessionCookie(c, "", -1)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
			return
		}

		c.Set("user", user)
		c.Next()
	}
}

// OAuthLogin is a placeholder handler for third-party OAuth authentication.
// TODO: Consider adding Google and GitHub OAuth for login options alongside OTP.
func (a *API) OAuthLogin(c *gin.Context) {
	// TODO: Implement Google and GitHub OAuth login flows alongside OTP authentication.
	c.JSON(http.StatusNotImplemented, gin.H{"error": "OAuth login not yet implemented"})
}

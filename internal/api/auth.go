package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
)

const (
	SessionCookieName = "travel_session"
	sessionTTL        = 7 * 24 * time.Hour
)

func isSecureRequest(c *gin.Context) bool {
	if c.Request != nil && c.Request.TLS != nil {
		return true
	}
	return strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

// setSessionCookie writes (or deletes when maxAge < 0) an HttpOnly session cookie.
func setSessionCookie(c *gin.Context, sessionID string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(SessionCookieName, sessionID, maxAge, "/", "", isSecureRequest(c), true)
}

func setOAuthStateCookie(c *gin.Context, value string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(OAuthStateCookieName, value, maxAge, "/api/auth", "", isSecureRequest(c), true)
}

func redirectWithAuthError(c *gin.Context, nextPath, errCode string) {
	target := sanitizeNextPath(nextPath)
	parsed, err := url.Parse(target)
	if err != nil {
		c.Redirect(http.StatusFound, "/?auth_error="+url.QueryEscape(errCode))
		return
	}
	q := parsed.Query()
	q.Set("auth_error", errCode)
	parsed.RawQuery = q.Encode()
	c.Redirect(http.StatusFound, parsed.String())
}

// OAuthStartProvider returns a Gin handler that initiates OAuth for a fixed provider.
func (a *API) OAuthStartProvider(provider string) gin.HandlerFunc {
	return func(c *gin.Context) {
		a.oauthStart(c, provider)
	}
}

// OAuthCallbackProvider returns a Gin handler that completes OAuth for a fixed provider.
func (a *API) OAuthCallbackProvider(provider string) gin.HandlerFunc {
	return func(c *gin.Context) {
		a.oauthCallback(c, provider)
	}
}

// oauthStart handles GET /api/auth/{google|github}.
// Generates a CSRF state token (plus PKCE verifier for Google), stores it in a short-lived
// HttpOnly cookie, and redirects the browser to the provider's consent screen.
func (a *API) oauthStart(c *gin.Context, provider string) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	nextPath := sanitizeNextPath(c.Query("next"))

	if provider != "google" && provider != "github" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Unsupported OAuth provider"})
		return
	}

	providerCfg := a.OAuth.providerConfig(provider)
	if providerCfg == nil {
		redirectWithAuthError(c, nextPath, "provider_not_configured")
		return
	}

	state, err := generateRandomHex(32)
	if err != nil {
		redirectWithAuthError(c, nextPath, "oauth_failed")
		return
	}

	var verifier string
	if providerCfg.UsePKCE {
		verifier, err = generatePKCEVerifier()
		if err != nil {
			redirectWithAuthError(c, nextPath, "oauth_failed")
			return
		}
	}

	encoded, err := encodeOAuthState(oauthStatePayload{
		State:    state,
		Verifier: verifier,
		Next:     nextPath,
	})
	if err != nil {
		redirectWithAuthError(c, nextPath, "oauth_failed")
		return
	}

	setOAuthStateCookie(c, encoded, int(oauthStateTTL.Seconds()))
	authURL := buildAuthorizeURL(providerCfg, a.OAuth.redirectURI(provider), state, verifier)
	c.Redirect(http.StatusFound, authURL)
}

// oauthCallback handles GET /api/auth/{google|github}/callback.
// Verifies CSRF state, exchanges the authorization code, upserts the user via oauth_accounts,
// starts a Valkey session, and sets the HttpOnly travel_session cookie.
func (a *API) oauthCallback(c *gin.Context, provider string) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "google" && provider != "github" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Unsupported OAuth provider"})
		return
	}

	// Read and immediately invalidate the single-use OAuth state cookie.
	stateCookie, cookieErr := c.Cookie(OAuthStateCookieName)
	setOAuthStateCookie(c, "", -1)

	nextPath := "/bookings"
	var statePayload *oauthStatePayload
	if cookieErr == nil && stateCookie != "" {
		if decoded, err := decodeOAuthState(stateCookie); err == nil {
			statePayload = decoded
			nextPath = sanitizeNextPath(decoded.Next)
		}
	}

	if providerErr := strings.TrimSpace(c.Query("error")); providerErr != "" {
		switch providerErr {
		case "access_denied":
			redirectWithAuthError(c, nextPath, "access_denied")
		case "invalid_client", "unauthorized_client", "invalid_grant":
			redirectWithAuthError(c, nextPath, "oauth_credentials_error")
		default:
			redirectWithAuthError(c, nextPath, "oauth_failed")
		}
		return
	}

	queryState := strings.TrimSpace(c.Query("state"))
	code := strings.TrimSpace(c.Query("code"))
	if statePayload == nil || !constantTimeEqual(statePayload.State, queryState) || code == "" {
		redirectWithAuthError(c, nextPath, "invalid_state")
		return
	}

	providerCfg := a.OAuth.providerConfig(provider)
	if providerCfg == nil {
		redirectWithAuthError(c, nextPath, "provider_not_configured")
		return
	}

	ctx := c.Request.Context()
	httpClient := a.OAuth.httpClient()
	accessToken, err := exchangeAuthCode(
		ctx,
		httpClient,
		providerCfg,
		code,
		a.OAuth.redirectURI(provider),
		statePayload.Verifier,
	)
	if err != nil {
		if errors.Is(err, ErrOAuthCredentials) {
			redirectWithAuthError(c, nextPath, "oauth_credentials_error")
			return
		}
		redirectWithAuthError(c, nextPath, "oauth_failed")
		return
	}

	var identity db.OAuthIdentity
	switch provider {
	case "google":
		identity, err = fetchGoogleIdentity(ctx, httpClient, providerCfg, accessToken)
	case "github":
		identity, err = fetchGitHubIdentity(ctx, httpClient, providerCfg, accessToken)
	}
	if err != nil {
		if errors.Is(err, ErrOAuthCredentials) {
			redirectWithAuthError(c, nextPath, "oauth_credentials_error")
			return
		}
		redirectWithAuthError(c, nextPath, "oauth_failed")
		return
	}

	user, err := a.DB.UpsertOAuthUser(identity)
	if err != nil {
		if errors.Is(err, db.ErrUnverifiedEmail) {
			redirectWithAuthError(c, nextPath, "email_unverified")
			return
		}
		if errors.Is(err, db.ErrMissingEmail) {
			redirectWithAuthError(c, nextPath, "missing_email")
			return
		}
		redirectWithAuthError(c, nextPath, "oauth_failed")
		return
	}

	sessionID, err := a.Sessions.Create(user.ID, sessionTTL)
	if err != nil {
		redirectWithAuthError(c, nextPath, "session_failed")
		return
	}

	setSessionCookie(c, sessionID, int(sessionTTL.Seconds()))
	c.Redirect(http.StatusFound, nextPath)
}

// DemoLogin handles POST /api/auth/demo.
// Strictly gated behind ENABLE_DEMO_LOGIN=true for offline local development and screenshot scripts.
func (a *API) DemoLogin(c *gin.Context) {
	if a.OAuth == nil || !a.OAuth.EnableDemoLogin {
		c.JSON(http.StatusNotFound, gin.H{"error": "Demo login is disabled"})
		return
	}

	user, err := a.DB.EnsureDemoUser()
	if err != nil || user == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load demo account"})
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

func (a *API) authCapabilities() gin.H {
	googleEnabled := a.OAuth != nil && a.OAuth.Google != nil
	githubEnabled := a.OAuth != nil && a.OAuth.GitHub != nil
	demoEnabled := a.OAuth != nil && a.OAuth.EnableDemoLogin
	return gin.H{
		"providers": gin.H{
			"google": googleEnabled,
			"github": githubEnabled,
		},
		"demoLoginEnabled": demoEnabled,
	}
}

// Me handles GET /api/auth/me
func (a *API) Me(c *gin.Context) {
	caps := a.authCapabilities()
	fcConnected := a.isFlightClawConnected(c)
	user, err := a.resolveSessionUser(c)
	if err != nil || user == nil {
		setSessionCookie(c, "", -1)
		c.JSON(http.StatusOK, gin.H{
			"authenticated":       false,
			"user":                nil,
			"providers":           caps["providers"],
			"demoLoginEnabled":    caps["demoLoginEnabled"],
			"flightclawConnected": fcConnected,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"authenticated":       true,
		"user":                user,
		"providers":           caps["providers"],
		"demoLoginEnabled":    caps["demoLoginEnabled"],
		"flightclawConnected": fcConnected,
	})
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

func currentUser(c *gin.Context) (*db.User, bool) {
	raw, exists := c.Get("user")
	if !exists {
		return nil, false
	}
	user, ok := raw.(*db.User)
	return user, ok && user != nil
}

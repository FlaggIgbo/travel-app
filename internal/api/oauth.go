package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"travel-app/internal/db"
)

// ErrOAuthCredentials indicates a 4xx client or credentials error returned by the OAuth provider.
var ErrOAuthCredentials = errors.New("oauth provider credentials error")

type oauthHTTPError struct {
	Endpoint   string
	StatusCode int
}

func (e *oauthHTTPError) Error() string {
	return fmt.Sprintf("%s returned HTTP %d", e.Endpoint, e.StatusCode)
}

func (e *oauthHTTPError) Unwrap() error {
	if e.StatusCode >= 400 && e.StatusCode < 500 {
		return ErrOAuthCredentials
	}
	return nil
}

func isOAuthCredentialsErrorCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "invalid_client", "unauthorized_client", "invalid_grant", "invalid_token",
		"incorrect_client_credentials", "bad_verification_code":
		return true
	default:
		return false
	}
}

const (
	OAuthStateCookieName = "travel_oauth_state"
	oauthStateTTL        = 10 * time.Minute
)

// OAuthProviderConfig holds credentials and endpoints for a single OAuth2 provider.
type OAuthProviderConfig struct {
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	UserInfoURL  string
	EmailsURL    string // GitHub only: fetches verified email list
	Scopes       []string
	UsePKCE      bool
}

// OAuthConfig holds OAuth provider configurations and auth runtime flags.
type OAuthConfig struct {
	BaseURL         string
	Google          *OAuthProviderConfig
	GitHub          *OAuthProviderConfig
	EnableDemoLogin bool
	Mock            *MockOAuthServer
	HTTPClient      *http.Client
}

// OAuthConfigFromEnv builds OAuthConfig from environment variables.
// When ENABLE_MOCK_OAUTH=true and ENV != production, Google and GitHub are wired
// to the local HTML MockOAuthServer so the full OAuth flow can be tested offline.
func OAuthConfigFromEnv() *OAuthConfig {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_BASE_URL")), "/")
	if baseURL == "" {
		baseURL = "http://localhost:5173"
	}

	isProduction := strings.EqualFold(strings.TrimSpace(os.Getenv("ENV")), "production")
	enableMock := strings.EqualFold(strings.TrimSpace(os.Getenv("ENABLE_MOCK_OAUTH")), "true") && !isProduction

	cfg := &OAuthConfig{
		BaseURL:         baseURL,
		EnableDemoLogin: strings.EqualFold(strings.TrimSpace(os.Getenv("ENABLE_DEMO_LOGIN")), "true"),
		HTTPClient:      &http.Client{Timeout: 10 * time.Second},
	}

	if enableMock {
		mockServer := NewMockOAuthServer()
		cfg.Mock = mockServer
		cfg.HTTPClient = &http.Client{Transport: mockServer, Timeout: 10 * time.Second}
		cfg.Google = &OAuthProviderConfig{
			ClientID:     "mock-google-client-id",
			ClientSecret: "mock-google-client-secret",
			AuthURL:      "/api/auth/mock/google/authorize",
			TokenURL:     mockOAuthHost + "/google/token",
			UserInfoURL:  mockOAuthHost + "/google/userinfo",
			Scopes:       []string{"openid", "email", "profile"},
			UsePKCE:      true,
		}
		cfg.GitHub = &OAuthProviderConfig{
			ClientID:     "mock-github-client-id",
			ClientSecret: "mock-github-client-secret",
			AuthURL:      "/api/auth/mock/github/authorize",
			TokenURL:     mockOAuthHost + "/github/token",
			UserInfoURL:  mockOAuthHost + "/github/user",
			EmailsURL:    mockOAuthHost + "/github/emails",
			Scopes:       []string{"read:user", "user:email"},
			UsePKCE:      false,
		}
		return cfg
	}

	if id, secret := strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")), strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET")); id != "" && secret != "" {
		cfg.Google = &OAuthProviderConfig{
			ClientID:     id,
			ClientSecret: secret,
			AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			UserInfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
			Scopes:       []string{"openid", "email", "profile"},
			UsePKCE:      true,
		}
	}

	if id, secret := strings.TrimSpace(os.Getenv("GITHUB_CLIENT_ID")), strings.TrimSpace(os.Getenv("GITHUB_CLIENT_SECRET")); id != "" && secret != "" {
		cfg.GitHub = &OAuthProviderConfig{
			ClientID:     id,
			ClientSecret: secret,
			AuthURL:      "https://github.com/login/oauth/authorize",
			TokenURL:     "https://github.com/login/oauth/access_token",
			UserInfoURL:  "https://api.github.com/user",
			EmailsURL:    "https://api.github.com/user/emails",
			Scopes:       []string{"read:user", "user:email"},
			UsePKCE:      false,
		}
	}

	return cfg
}

func (c *OAuthConfig) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (c *OAuthConfig) providerConfig(provider string) *OAuthProviderConfig {
	if c == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "google":
		return c.Google
	case "github":
		return c.GitHub
	default:
		return nil
	}
}

func (c *OAuthConfig) redirectURI(provider string) string {
	base := "http://localhost:5173"
	if c != nil && strings.TrimSpace(c.BaseURL) != "" {
		base = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	}
	return fmt.Sprintf("%s/api/auth/%s/callback", base, provider)
}

type oauthStatePayload struct {
	State    string `json:"s"`
	Verifier string `json:"v,omitempty"`
	Next     string `json:"n,omitempty"`
}

func generateRandomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func generatePKCEVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func encodeOAuthState(p oauthStatePayload) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeOAuthState(encoded string) (*oauthStatePayload, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	var p oauthStatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func constantTimeEqual(a, b string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// sanitizeNextPath allows only relative in-app paths (preventing open redirects).
func sanitizeNextPath(raw string) string {
	next := strings.TrimSpace(raw)
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		return "/bookings"
	}
	return next
}

func buildAuthorizeURL(cfg *OAuthProviderConfig, redirectURI, state, pkceVerifier string) string {
	q := url.Values{}
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(cfg.Scopes, " "))
	q.Set("state", state)
	if cfg.UsePKCE && pkceVerifier != "" {
		q.Set("code_challenge", pkceS256Challenge(pkceVerifier))
		q.Set("code_challenge_method", "S256")
	}
	return cfg.AuthURL + "?" + q.Encode()
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	Error       string `json:"error"`
	ErrorDesc   string `json:"error_description"`
}

func exchangeAuthCode(ctx context.Context, client *http.Client, cfg *OAuthProviderConfig, code, redirectURI, pkceVerifier string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", cfg.ClientID)
	form.Set("client_secret", cfg.ClientSecret)
	if cfg.UsePKCE && pkceVerifier != "" {
		form.Set("code_verifier", pkceVerifier)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("failed reading token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &oauthHTTPError{Endpoint: "token endpoint", StatusCode: resp.StatusCode}
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", fmt.Errorf("failed parsing token response: %w", err)
	}
	if tr.Error != "" {
		if isOAuthCredentialsErrorCode(tr.Error) {
			return "", fmt.Errorf("oauth token error %s: %w", tr.Error, ErrOAuthCredentials)
		}
		return "", fmt.Errorf("oauth token error: %s", tr.Error)
	}
	if strings.TrimSpace(tr.AccessToken) == "" {
		return "", errors.New("oauth token response missing access_token")
	}
	return tr.AccessToken, nil
}

func fetchGoogleIdentity(ctx context.Context, client *http.Client, cfg *OAuthProviderConfig, accessToken string) (db.OAuthIdentity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.UserInfoURL, nil)
	if err != nil {
		return db.OAuthIdentity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return db.OAuthIdentity{}, fmt.Errorf("google userinfo request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return db.OAuthIdentity{}, &oauthHTTPError{Endpoint: "google userinfo", StatusCode: resp.StatusCode}
	}

	var profile struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&profile); err != nil {
		return db.OAuthIdentity{}, fmt.Errorf("failed parsing google userinfo: %w", err)
	}

	return db.OAuthIdentity{
		Provider:       "google",
		ProviderUserID: profile.Sub,
		Email:          profile.Email,
		EmailVerified:  profile.EmailVerified,
		Name:           profile.Name,
		AvatarURL:      profile.Picture,
	}, nil
}

func fetchGitHubIdentity(ctx context.Context, client *http.Client, cfg *OAuthProviderConfig, accessToken string) (db.OAuthIdentity, error) {
	userReq, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.UserInfoURL, nil)
	if err != nil {
		return db.OAuthIdentity{}, err
	}
	userReq.Header.Set("Authorization", "Bearer "+accessToken)
	userReq.Header.Set("Accept", "application/vnd.github+json")
	userReq.Header.Set("User-Agent", "travel-app")

	userResp, err := client.Do(userReq)
	if err != nil {
		return db.OAuthIdentity{}, fmt.Errorf("github user request failed: %w", err)
	}
	defer userResp.Body.Close()

	if userResp.StatusCode < 200 || userResp.StatusCode >= 300 {
		return db.OAuthIdentity{}, &oauthHTTPError{Endpoint: "github user endpoint", StatusCode: userResp.StatusCode}
	}

	var ghUser struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
		Email     string `json:"email"`
	}
	if err := json.NewDecoder(io.LimitReader(userResp.Body, 1<<20)).Decode(&ghUser); err != nil {
		return db.OAuthIdentity{}, fmt.Errorf("failed parsing github user: %w", err)
	}
	if ghUser.ID == 0 {
		return db.OAuthIdentity{}, errors.New("github user response missing id")
	}

	displayName := strings.TrimSpace(ghUser.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(ghUser.Login)
	}

	email, emailVerified, err := fetchGitHubPrimaryEmail(ctx, client, cfg.EmailsURL, accessToken)
	if err != nil {
		return db.OAuthIdentity{}, err
	}
	// If /user/emails returned nothing, fall back to public profile email (unverified)
	if email == "" && ghUser.Email != "" {
		email = ghUser.Email
		emailVerified = false
	}

	return db.OAuthIdentity{
		Provider:       "github",
		ProviderUserID: strconv.FormatInt(ghUser.ID, 10),
		Email:          email,
		EmailVerified:  emailVerified,
		Name:           displayName,
		AvatarURL:      ghUser.AvatarURL,
	}, nil
}

func fetchGitHubPrimaryEmail(ctx context.Context, client *http.Client, emailsURL, accessToken string) (string, bool, error) {
	if strings.TrimSpace(emailsURL) == "" {
		return "", false, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, emailsURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "travel-app")

	resp, err := client.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("github emails request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false, &oauthHTTPError{Endpoint: "github emails endpoint", StatusCode: resp.StatusCode}
	}

	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&emails); err != nil {
		return "", false, fmt.Errorf("failed parsing github emails: %w", err)
	}

	// Prefer primary + verified
	for _, e := range emails {
		if e.Primary && e.Verified && strings.TrimSpace(e.Email) != "" {
			return e.Email, true, nil
		}
	}
	// Fallback: any verified email
	for _, e := range emails {
		if e.Verified && strings.TrimSpace(e.Email) != "" {
			return e.Email, true, nil
		}
	}
	// Fallback: primary unverified (will be rejected by UpsertOAuthUser when linking/creating)
	for _, e := range emails {
		if e.Primary && strings.TrimSpace(e.Email) != "" {
			return e.Email, false, nil
		}
	}
	return "", false, nil
}

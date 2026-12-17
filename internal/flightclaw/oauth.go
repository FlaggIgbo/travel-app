package flightclaw

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const DefaultMCPURL = "https://mcp.flightclaw.com/mcp"

// ErrUnauthorized indicates the FlightClaw MCP server rejected the bearer token (HTTP 401).
var ErrUnauthorized = errors.New("flightclaw unauthorized")

// Token represents an OAuth 2.1 access/refresh token pair for a FlightClaw user.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	ClientID     string    `json:"client_id,omitempty"`
	ClientSecret string    `json:"client_secret,omitempty"`
}

// IsExpired reports whether the access token is expired (with a 60s safety skew).
func (t *Token) IsExpired() bool {
	if t == nil || strings.TrimSpace(t.AccessToken) == "" {
		return true
	}
	if t.ExpiresAt.IsZero() {
		return false
	}
	return time.Now().Add(60 * time.Second).After(t.ExpiresAt)
}

// AuthServerMetadata holds RFC 8414 / OIDC discovery fields for the MCP OAuth server.
type AuthServerMetadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	ScopesSupported       []string `json:"scopes_supported"`
}

// RegisteredClient holds the result of RFC 7591 Dynamic Client Registration.
type RegisteredClient struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
}

// Client speaks OAuth 2.1 (DCR + PKCE) and Streamable HTTP MCP to FlightClaw.
type Client struct {
	MCPURL     string
	HTTPClient *http.Client

	mu          sync.RWMutex
	meta        *AuthServerMetadata
	metaFetched time.Time
	clients     map[string]*RegisteredClient // keyed by redirectURI
}

// NewClient constructs a FlightClaw MCP client.
func NewClient(mcpURL string, httpClient *http.Client) *Client {
	mcpURL = strings.TrimSpace(mcpURL)
	if mcpURL == "" {
		mcpURL = DefaultMCPURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		MCPURL:     mcpURL,
		HTTPClient: httpClient,
		clients:    make(map[string]*RegisteredClient),
	}
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// GeneratePKCEVerifier returns a cryptographically random RFC 7636 code verifier.
func GeneratePKCEVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// PKCES256Challenge computes the S256 code challenge for a PKCE verifier.
func PKCES256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// DiscoverAuthMetadata resolves RFC 9728 protected resource metadata and RFC 8414
// authorization server metadata for the configured MCPURL.
func (c *Client) DiscoverAuthMetadata(ctx context.Context) (*AuthServerMetadata, error) {
	c.mu.RLock()
	if c.meta != nil && time.Since(c.metaFetched) < 30*time.Minute {
		meta := *c.meta
		c.mu.RUnlock()
		return &meta, nil
	}
	c.mu.RUnlock()

	parsed, err := url.Parse(c.MCPURL)
	if err != nil {
		return nil, fmt.Errorf("invalid FlightClaw MCP URL: %w", err)
	}
	origin := fmt.Sprintf("%s://%s", parsed.Scheme, parsed.Host)

	// 1. Try RFC 9728 Protected Resource Metadata to locate authorization_servers.
	authServerOrigin := origin
	prmCandidates := []string{}
	if cleanPath := strings.TrimRight(parsed.Path, "/"); cleanPath != "" {
		prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource"+cleanPath)
	}
	prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource")

	for _, prmURL := range prmCandidates {
		var prm struct {
			AuthorizationServers []string `json:"authorization_servers"`
		}
		if err := c.fetchJSON(ctx, prmURL, &prm); err == nil && len(prm.AuthorizationServers) > 0 {
			if s := strings.TrimRight(strings.TrimSpace(prm.AuthorizationServers[0]), "/"); s != "" {
				authServerOrigin = s
				break
			}
		}
	}

	// 2. Fetch RFC 8414 Authorization Server Metadata (or OIDC discovery fallback).
	asCandidates := []string{
		authServerOrigin + "/.well-known/oauth-authorization-server",
		authServerOrigin + "/.well-known/openid-configuration",
	}
	var discovered *AuthServerMetadata
	var lastErr error
	for _, asURL := range asCandidates {
		var meta AuthServerMetadata
		if err := c.fetchJSON(ctx, asURL, &meta); err == nil && meta.AuthorizationEndpoint != "" && meta.TokenEndpoint != "" {
			discovered = &meta
			break
		} else if err != nil {
			lastErr = err
		}
	}
	if discovered == nil {
		return nil, fmt.Errorf("failed to discover FlightClaw OAuth metadata: %w", lastErr)
	}

	c.mu.Lock()
	c.meta = discovered
	c.metaFetched = time.Now()
	c.mu.Unlock()

	out := *discovered
	return &out, nil
}

func (c *Client) fetchJSON(ctx context.Context, targetURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s returned HTTP %d", targetURL, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}

// EnsureRegisteredClient performs RFC 7591 Dynamic Client Registration for redirectURI
// (caching the result in memory per redirectURI).
func (c *Client) EnsureRegisteredClient(ctx context.Context, meta *AuthServerMetadata, redirectURI string) (*RegisteredClient, error) {
	c.mu.RLock()
	if existing, ok := c.clients[redirectURI]; ok && existing.ClientID != "" {
		cp := *existing
		c.mu.RUnlock()
		return &cp, nil
	}
	c.mu.RUnlock()

	if meta == nil || strings.TrimSpace(meta.RegistrationEndpoint) == "" {
		return nil, errors.New("FlightClaw OAuth server does not advertise a registration_endpoint")
	}

	payload := map[string]any{
		"client_name":                "Travel App",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RegistrationEndpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("dynamic client registration failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("reading registration response failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("dynamic client registration returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var reg RegisteredClient
	if err := json.Unmarshal(body, &reg); err != nil {
		return nil, fmt.Errorf("parsing registration response failed: %w", err)
	}
	if strings.TrimSpace(reg.ClientID) == "" {
		return nil, errors.New("dynamic client registration response missing client_id")
	}

	c.mu.Lock()
	if c.clients == nil {
		c.clients = make(map[string]*RegisteredClient)
	}
	c.clients[redirectURI] = &reg
	c.mu.Unlock()

	cp := reg
	return &cp, nil
}

// BuildAuthorizeURL discovers OAuth metadata, registers a dynamic client if needed,
// and returns the authorization URL along with the registered client details.
func (c *Client) BuildAuthorizeURL(ctx context.Context, redirectURI, state, pkceVerifier string) (string, *RegisteredClient, error) {
	meta, err := c.DiscoverAuthMetadata(ctx)
	if err != nil {
		return "", nil, err
	}
	reg, err := c.EnsureRegisteredClient(ctx, meta, redirectURI)
	if err != nil {
		return "", nil, err
	}

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", reg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", PKCES256Challenge(pkceVerifier))
	q.Set("code_challenge_method", "S256")
	q.Set("resource", c.MCPURL)
	if len(meta.ScopesSupported) > 0 {
		q.Set("scope", strings.Join(meta.ScopesSupported, " "))
	}

	sep := "?"
	if strings.Contains(meta.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return meta.AuthorizationEndpoint + sep + q.Encode(), reg, nil
}

// ExchangeCode exchanges an authorization code + PKCE verifier for a FlightClaw OAuth token.
func (c *Client) ExchangeCode(ctx context.Context, redirectURI, code, pkceVerifier, clientID, clientSecret string) (*Token, error) {
	meta, err := c.DiscoverAuthMetadata(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(clientID) == "" {
		reg, err := c.EnsureRegisteredClient(ctx, meta, redirectURI)
		if err != nil {
			return nil, err
		}
		clientID = reg.ClientID
		clientSecret = reg.ClientSecret
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	form.Set("code_verifier", pkceVerifier)
	form.Set("resource", c.MCPURL)

	tok, err := c.postTokenForm(ctx, meta.TokenEndpoint, form)
	if err != nil {
		return nil, err
	}
	tok.ClientID = clientID
	tok.ClientSecret = clientSecret
	return tok, nil
}

// RefreshToken refreshes an expired FlightClaw OAuth token using its refresh_token.
func (c *Client) RefreshToken(ctx context.Context, existing *Token) (*Token, error) {
	if existing == nil || strings.TrimSpace(existing.RefreshToken) == "" {
		return nil, errors.New("no refresh token available")
	}
	meta, err := c.DiscoverAuthMetadata(ctx)
	if err != nil {
		return nil, err
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", existing.RefreshToken)
	if existing.ClientID != "" {
		form.Set("client_id", existing.ClientID)
	}
	if existing.ClientSecret != "" {
		form.Set("client_secret", existing.ClientSecret)
	}
	form.Set("resource", c.MCPURL)

	tok, err := c.postTokenForm(ctx, meta.TokenEndpoint, form)
	if err != nil {
		return nil, err
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = existing.RefreshToken
	}
	tok.ClientID = existing.ClientID
	tok.ClientSecret = existing.ClientSecret
	return tok, nil
}

func (c *Client) postTokenForm(ctx context.Context, tokenEndpoint string, form url.Values) (*Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("FlightClaw token request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("failed reading FlightClaw token response: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("FlightClaw token endpoint returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var tr struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
		ErrorDesc    string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("failed parsing FlightClaw token response: %w", err)
	}
	if tr.Error != "" {
		return nil, fmt.Errorf("FlightClaw token error (%s): %s", tr.Error, tr.ErrorDesc)
	}
	if strings.TrimSpace(tr.AccessToken) == "" {
		return nil, errors.New("FlightClaw token response missing access_token")
	}

	tok := &Token{
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		TokenType:    tr.TokenType,
		Scope:        tr.Scope,
	}
	if tr.ExpiresIn > 0 {
		tok.ExpiresAt = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	return tok, nil
}

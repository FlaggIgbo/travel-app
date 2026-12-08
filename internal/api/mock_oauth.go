package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const mockOAuthHost = "https://mock-oauth.local"

type mockAuthCode struct {
	Provider       string
	ProviderUserID string
	Email          string
	EmailVerified  bool
	Name           string
	AvatarURL      string
	CodeChallenge  string
	SimulateStage  string
	SimulateStatus int
	SimulateError  string
	ExpiresAt      time.Time
}

// MockOAuthServer simulates Google and GitHub OAuth2 authorization, token exchange,
// and userinfo/emails endpoints for offline local development (ENABLE_MOCK_OAUTH=true).
type MockOAuthServer struct {
	mu     sync.Mutex
	codes  map[string]mockAuthCode
	tokens map[string]mockAuthCode
}

// NewMockOAuthServer creates an in-memory mock OAuth2 provider.
func NewMockOAuthServer() *MockOAuthServer {
	return &MockOAuthServer{
		codes:  make(map[string]mockAuthCode),
		tokens: make(map[string]mockAuthCode),
	}
}

func (m *MockOAuthServer) issueCode(entry mockAuthCode) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := "mock_code_" + hex.EncodeToString(b)
	entry.ExpiresAt = time.Now().UTC().Add(5 * time.Minute)
	m.mu.Lock()
	m.codes[code] = entry
	m.mu.Unlock()
	return code, nil
}

func (m *MockOAuthServer) consumeCode(code string) (mockAuthCode, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.codes[code]
	if !ok {
		return mockAuthCode{}, false
	}
	delete(m.codes, code)
	if time.Now().UTC().After(entry.ExpiresAt) {
		return mockAuthCode{}, false
	}
	return entry, true
}

func (m *MockOAuthServer) issueToken(entry mockAuthCode) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := "mock_tok_" + hex.EncodeToString(b)
	entry.ExpiresAt = time.Now().UTC().Add(5 * time.Minute)
	m.mu.Lock()
	m.tokens[tok] = entry
	m.mu.Unlock()
	return tok, nil
}

func (m *MockOAuthServer) lookupToken(tok string) (mockAuthCode, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.tokens[tok]
	if !ok || time.Now().UTC().After(entry.ExpiresAt) {
		return mockAuthCode{}, false
	}
	return entry, true
}

// RoundTrip implements http.RoundTripper so exchangeAuthCode and fetch*Identity
// run unmodified in-process against the mock OAuth server without loopback port issues.
func (m *MockOAuthServer) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	m.serveAPI(rec, req)
	return rec.Result(), nil
}

func (m *MockOAuthServer) serveAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/google/token", "/github/token":
		if err := r.ParseForm(); err != nil {
			http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		entry, ok := m.consumeCode(r.FormValue("code"))
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		if entry.CodeChallenge != "" {
			verifier := r.FormValue("code_verifier")
			if verifier == "" || pkceS256Challenge(verifier) != entry.CodeChallenge {
				http.Error(w, `{"error":"invalid_grant","error_description":"pkce_mismatch"}`, http.StatusBadRequest)
				return
			}
		}
		if entry.SimulateStage == "token" && entry.SimulateStatus >= 400 && entry.SimulateStatus < 500 {
			errCode := entry.SimulateError
			if errCode == "" {
				errCode = "invalid_client"
			}
			w.WriteHeader(entry.SimulateStatus)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":             errCode,
				"error_description": "Simulated 4xx OAuth credentials error",
			})
			return
		}
		tok, err := m.issueToken(entry)
		if err != nil {
			http.Error(w, `{"error":"server_error"}`, http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"access_token": tok,
			"token_type":   "Bearer",
		})
	case "/google/userinfo":
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		entry, ok := m.lookupToken(tok)
		if !ok || entry.Provider != "google" {
			http.Error(w, `{"error":"invalid_token"}`, http.StatusUnauthorized)
			return
		}
		if entry.SimulateStage == "userinfo" && entry.SimulateStatus >= 400 && entry.SimulateStatus < 500 {
			errCode := entry.SimulateError
			if errCode == "" {
				errCode = "invalid_token"
			}
			w.WriteHeader(entry.SimulateStatus)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":             errCode,
				"error_description": "Simulated 4xx OAuth userinfo error",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":            entry.ProviderUserID,
			"email":          entry.Email,
			"email_verified": entry.EmailVerified,
			"name":           entry.Name,
			"picture":        entry.AvatarURL,
		})
	case "/github/user":
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		entry, ok := m.lookupToken(tok)
		if !ok || entry.Provider != "github" {
			http.Error(w, `{"error":"invalid_token"}`, http.StatusUnauthorized)
			return
		}
		if entry.SimulateStage == "userinfo" && entry.SimulateStatus >= 400 && entry.SimulateStatus < 500 {
			errCode := entry.SimulateError
			if errCode == "" {
				errCode = "invalid_token"
			}
			w.WriteHeader(entry.SimulateStatus)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":             errCode,
				"error_description": "Simulated 4xx OAuth userinfo error",
			})
			return
		}
		ghID, err := strconv.ParseInt(entry.ProviderUserID, 10, 64)
		if err != nil || ghID == 0 {
			ghID = 100001
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         ghID,
			"login":      strings.ToLower(strings.ReplaceAll(entry.Name, " ", "")),
			"name":       entry.Name,
			"avatar_url": entry.AvatarURL,
			"email":      nil, // simulate GitHub private email requiring /user/emails
		})
	case "/github/emails":
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		entry, ok := m.lookupToken(tok)
		if !ok || entry.Provider != "github" {
			http.Error(w, `{"error":"invalid_token"}`, http.StatusUnauthorized)
			return
		}
		if strings.TrimSpace(entry.Email) == "" {
			_ = json.NewEncoder(w).Encode([]map[string]any{})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"email":    entry.Email,
				"primary":  true,
				"verified": entry.EmailVerified,
			},
		})
	default:
		http.NotFound(w, r)
	}
}

var mockConsentTemplate = template.Must(template.New("mockConsent").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Mock {{.ProviderTitle}} OAuth — Travel App Dev</title>
  <style>
    :root { color-scheme: light dark; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; }
    body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: #0f172a; color: #e2e8f0; padding: 1.5rem; }
    @media (prefers-color-scheme: light) {
      body { background: #f1f5f9; color: #0f172a; }
      .card { background: #ffffff !important; border-color: #cbd5e1 !important; }
      input { background: #f8fafc !important; color: #0f172a !important; border-color: #cbd5e1 !important; }
      .preset { background: #f8fafc !important; color: #0f172a !important; border-color: #cbd5e1 !important; }
      .btn-cancel { background: #ffffff !important; color: #334155 !important; border-color: #cbd5e1 !important; }
    }
    .card { width: 100%; max-width: 460px; background: #1e293b; border: 1px solid #334155; border-radius: 14px; padding: 1.5rem; box-shadow: 0 20px 50px rgba(0,0,0,0.28); }
    .badge { display: inline-block; font-size: 0.72rem; font-weight: 700; letter-spacing: 0.04em; text-transform: uppercase; padding: 0.2rem 0.55rem; border-radius: 999px; background: #f59e0b22; color: #f59e0b; border: 1px solid #f59e0b55; margin-bottom: 0.65rem; }
    h1 { margin: 0 0 0.35rem; font-size: 1.25rem; }
    .sub { margin: 0 0 1rem; font-size: 0.88rem; opacity: 0.8; line-height: 1.4; }
    .scopes { font-size: 0.78rem; opacity: 0.75; margin-bottom: 1rem; padding: 0.5rem 0.75rem; border-radius: 8px; background: rgba(148,163,184,0.12); }
    .presets { display: flex; flex-wrap: wrap; gap: 0.45rem; margin-bottom: 1rem; }
    .preset { cursor: pointer; font-size: 0.78rem; font-weight: 600; padding: 0.35rem 0.65rem; border-radius: 8px; border: 1px solid #475569; background: #0f172a; color: #e2e8f0; }
    .preset:hover { border-color: #3b82f6; }
    form { display: flex; flex-direction: column; gap: 0.75rem; }
    label { display: flex; flex-direction: column; gap: 0.3rem; font-size: 0.82rem; font-weight: 600; }
    input[type="text"], input[type="email"] { padding: 0.55rem 0.7rem; border-radius: 8px; border: 1px solid #475569; background: #0f172a; color: #f8fafc; font-size: 0.92rem; }
    .checkbox-row { flex-direction: row; align-items: center; gap: 0.5rem; font-weight: 500; }
    .actions { display: flex; gap: 0.65rem; margin-top: 0.5rem; }
    .btn-approve { flex: 1; padding: 0.68rem 1rem; border: none; border-radius: 8px; background: #2563eb; color: #fff; font-weight: 600; font-size: 0.95rem; cursor: pointer; }
    .btn-approve:hover { background: #1d4ed8; }
    .btn-cancel { padding: 0.68rem 1rem; border-radius: 8px; border: 1px solid #475569; background: transparent; color: #e2e8f0; font-weight: 600; font-size: 0.9rem; cursor: pointer; text-decoration: none; text-align: center; }
    .error-sim { margin-top: 1rem; padding-top: 0.85rem; border-top: 1px dashed #475569; }
    .error-sim-title { font-size: 0.75rem; font-weight: 700; text-transform: uppercase; letter-spacing: 0.04em; color: #f87171; margin-bottom: 0.5rem; }
    .error-sim-btns { display: flex; flex-wrap: wrap; gap: 0.45rem; }
    .btn-sim-error { cursor: pointer; font-size: 0.76rem; font-weight: 600; padding: 0.35rem 0.65rem; border-radius: 8px; border: 1px solid #ef444488; background: #ef44441a; color: #fca5a5; }
    .btn-sim-error:hover { border-color: #ef4444; background: #ef444433; }
    @media (prefers-color-scheme: light) {
      .btn-sim-error { color: #b91c1c !important; background: #fef2f2 !important; border-color: #fca5a5 !important; }
    }
  </style>
</head>
<body>
  <div class="card">
    <div class="badge">Local Dev · Mock {{.ProviderTitle}} OAuth</div>
    <h1>Continue to Travel App with {{.ProviderTitle}}</h1>
    <p class="sub">Simulated OAuth consent screen (<code>ENABLE_MOCK_OAUTH=true</code>). Exercises the full CSRF state, PKCE, callback, and <code>oauth_accounts</code> flow locally.</p>
    <div class="scopes"><strong>Scopes:</strong> {{.Scope}}</div>

    <div class="presets">
      <button type="button" class="preset" onclick="fillPreset('Alex Rivers','alex@travelapp.demo','100001',true)">Alex Rivers (Seeded)</button>
      <button type="button" class="preset" onclick="fillPreset('Jordan Rivera','jordan@example.com','200002',true)">Jordan Rivera (New User)</button>
      <button type="button" class="preset" onclick="fillPreset('Unverified Test','alex@travelapp.demo','999999',false)">Unverified Email Test</button>
    </div>

    <form method="POST" action="/api/auth/mock/{{.Provider}}/approve">
      <input type="hidden" name="state" value="{{.State}}" />
      <input type="hidden" name="redirect_uri" value="{{.RedirectURI}}" />
      <input type="hidden" name="code_challenge" value="{{.CodeChallenge}}" />

      <label>
        Display Name
        <input id="f-name" type="text" name="name" value="Alex Rivers" required />
      </label>
      <label>
        Email
        <input id="f-email" type="email" name="email" value="alex@travelapp.demo" required />
      </label>
      <label>
        Provider User ID ({{.IDLabel}})
        <input id="f-id" type="text" name="provider_user_id" value="100001" required />
      </label>
      <label class="checkbox-row">
        <input id="f-verified" type="checkbox" name="email_verified" value="true" checked />
        <span>Provider reports <code>email_verified: true</code></span>
      </label>

      <div class="actions">
        <a class="btn-cancel" href="{{.CancelURL}}">Cancel</a>
        <button type="submit" class="btn-approve">Approve &amp; Sign In</button>
      </div>

      <div class="error-sim">
        <div class="error-sim-title">Simulate 4xx OAuth Provider Errors</div>
        <div class="error-sim-btns">
          <button type="submit" name="simulate_error" value="token:401:invalid_client" class="btn-sim-error" data-testid="mock-error-401">401 Invalid Credentials</button>
          <button type="submit" name="simulate_error" value="token:400:invalid_grant" class="btn-sim-error" data-testid="mock-error-400">400 Invalid Grant</button>
          <button type="submit" name="simulate_error" value="userinfo:403:invalid_token" class="btn-sim-error" data-testid="mock-error-403">403 Userinfo Forbidden</button>
        </div>
      </div>
    </form>
  </div>
  <script>
    function fillPreset(name, email, id, verified) {
      document.getElementById('f-name').value = name;
      document.getElementById('f-email').value = email;
      document.getElementById('f-id').value = id;
      document.getElementById('f-verified').checked = verified;
    }
  </script>
</body>
</html>`))

// MockOAuthAuthorize handles GET /api/auth/mock/{google|github}/authorize (dev only).
func (a *API) MockOAuthAuthorize(provider string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.OAuth == nil || a.OAuth.Mock == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Mock OAuth is disabled"})
			return
		}

		state := c.Query("state")
		redirectURI := c.Query("redirect_uri")
		if redirectURI == "" {
			redirectURI = a.OAuth.redirectURI(provider)
		}
		scope := c.Query("scope")
		codeChallenge := c.Query("code_challenge")

		cancelURL := redirectURI + "?error=access_denied&state=" + url.QueryEscape(state)
		providerTitle := "Google"
		idLabel := "sub"
		if provider == "github" {
			providerTitle = "GitHub"
			idLabel = "numeric id"
		}

		c.Header("Content-Type", "text/html; charset=utf-8")
		c.Status(http.StatusOK)
		_ = mockConsentTemplate.Execute(c.Writer, map[string]string{
			"Provider":      provider,
			"ProviderTitle": providerTitle,
			"IDLabel":       idLabel,
			"State":         state,
			"RedirectURI":   redirectURI,
			"Scope":         scope,
			"CodeChallenge": codeChallenge,
			"CancelURL":     cancelURL,
		})
	}
}

// MockOAuthApprove handles POST /api/auth/mock/{google|github}/approve (dev only).
func (a *API) MockOAuthApprove(provider string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.OAuth == nil || a.OAuth.Mock == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Mock OAuth is disabled"})
			return
		}

		state := c.PostForm("state")
		redirectURI := c.PostForm("redirect_uri")
		expectedRedirect := a.OAuth.redirectURI(provider)
		// Only allow redirecting back to our own configured callback URI.
		if redirectURI != expectedRedirect {
			redirectURI = expectedRedirect
		}

		simStage, simStatus, simErrCode := parseMockSimulateError(c.PostForm("simulate_error"))

		code, err := a.OAuth.Mock.issueCode(mockAuthCode{
			Provider:       provider,
			ProviderUserID: strings.TrimSpace(c.PostForm("provider_user_id")),
			Email:          strings.TrimSpace(c.PostForm("email")),
			EmailVerified:  c.PostForm("email_verified") == "true",
			Name:           strings.TrimSpace(c.PostForm("name")),
			CodeChallenge:  strings.TrimSpace(c.PostForm("code_challenge")),
			SimulateStage:  simStage,
			SimulateStatus: simStatus,
			SimulateError:  simErrCode,
		})
		if err != nil {
			c.Redirect(http.StatusFound, redirectURI+"?error=server_error&state="+url.QueryEscape(state))
			return
		}

		q := url.Values{}
		q.Set("code", code)
		q.Set("state", state)
		c.Redirect(http.StatusFound, redirectURI+"?"+q.Encode())
	}
}

func parseMockSimulateError(raw string) (stage string, status int, errCode string) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 {
		return "", 0, ""
	}
	stage = strings.ToLower(strings.TrimSpace(parts[0]))
	if stage != "token" && stage != "userinfo" {
		return "", 0, ""
	}
	codeNum, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || codeNum < 400 || codeNum >= 500 {
		return "", 0, ""
	}
	if len(parts) >= 3 {
		errCode = strings.TrimSpace(parts[2])
	}
	return stage, codeNum, errCode
}

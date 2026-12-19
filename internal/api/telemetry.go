package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"travel-app/internal/telemetry"
)

const maxClientTelemetryBytes = 8 << 10 // 8 KB

func truncateTelemetryField(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}

// ClientTelemetry handles POST /api/telemetry.
// Forwards bounded browser errors and unhandled rejections to Axiom without exposing AXIOM_TOKEN.
func (a *API) ClientTelemetry(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxClientTelemetryBytes)
	var payload struct {
		Level   string `json:"level"`
		Event   string `json:"event"`
		Message string `json:"message"`
		Stack   string `json:"stack"`
		URL     string `json:"url"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.Status(http.StatusBadRequest)
		return
	}

	level := strings.ToLower(strings.TrimSpace(payload.Level))
	switch level {
	case "info", "warn", "error":
	default:
		level = "error"
	}

	event := truncateTelemetryField(payload.Event, 80)
	if event == "" {
		event = "client.error"
	}
	message := truncateTelemetryField(payload.Message, 1000)
	if message == "" {
		c.Status(http.StatusNoContent)
		return
	}

	fields := map[string]any{
		"source":     "browser",
		"message":    message,
		"page_url":   truncateTelemetryField(payload.URL, 500),
		"client_ip":  c.ClientIP(),
		"user_agent": truncateTelemetryField(c.Request.UserAgent(), 300),
	}
	if stack := truncateTelemetryField(payload.Stack, 2000); stack != "" {
		fields["stack"] = stack
	}

	telemetry.Log(level, event, fields)
	c.Status(http.StatusNoContent)
}

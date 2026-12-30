package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"travel-app/internal/llm"
)

// LLMScenarioSearch handles POST /api/llm/scenarios/search.
// It parses a creative multi-date, door-to-door travel prompt into a structured
// ScenarioTemplate and deterministically validates and expands candidate scenarios.
func (a *API) LLMScenarioSearch(c *gin.Context) {
	if a.DB != nil {
		llm.SetUsageRecorder(a.DB)
	}

	var req llm.ScenarioSearchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid scenario search parameters: " + err.Error()})
		return
	}

	ctx := llm.WithKVStore(c.Request.Context(), a.kvStore())
	if a.Geocoder != nil || a.Stays != nil {
		defaults := llm.DefaultLegPlannerDeps()
		if a.Geocoder != nil {
			defaults.Geocoder = a.Geocoder
		}
		if a.Stays != nil {
			defaults.Rates = a.Stays
		}
		ctx = llm.WithLegPlannerDeps(ctx, defaults)
	}
	if user, ok := currentUser(c); ok && user != nil && user.ID != "" {
		ctx = llm.WithChatSessionID(ctx, "scenario-search:"+user.ID)
	}

	// Parse, validate, and expand synchronously before any SSE headers are flushed so
	// 422 / 502 / 503 return real HTTP status codes.
	expanded, err := llm.PrepareScenarioSearch(ctx, req)
	if err != nil {
		_ = c.Error(err)
		writeLLMSearchError(c, err)
		return
	}

	resp := llm.ScenarioSearchResponse{
		Status:              "expanded",
		ExpandedScenarioSet: *expanded,
	}

	searcher := a.flightClawSearcherForRequest(c)
	if searcher != nil && !req.ExpandOnly {
		execResp, execErr := llm.DefaultScenarioExecutor.ExecuteScenarioSearch(ctx, expanded, searcher, nil)
		if execErr != nil {
			_ = c.Error(execErr)
			writeLLMSearchError(c, execErr)
			return
		}
		if execResp != nil {
			resp = *execResp
		}
	}

	if strings.Contains(strings.ToLower(c.GetHeader("Accept")), "text/event-stream") {
		streamScenarioSearchExpansion(c, resp)
		return
	}

	c.JSON(http.StatusOK, resp)
}

func streamScenarioSearchExpansion(c *gin.Context, resp llm.ScenarioSearchResponse) {
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	writeEvent := func(event string, payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, raw)
		c.Writer.Flush()
	}

	writeEvent("stage", gin.H{
		"stage":   "expanded",
		"message": fmt.Sprintf("Expanded %d candidate scenario(s) across %d unique flight leg(s).", len(resp.Scenarios), len(resp.UniqueFlightLegs)),
	})
	writeEvent("scenarios", resp.ExpandedScenarioSet)
	writeEvent("done", resp)
}

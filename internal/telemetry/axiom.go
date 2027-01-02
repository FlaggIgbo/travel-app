package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	defaultBaseURL       = "https://us-east-1.aws.edge.axiom.co"
	defaultDataset       = "travel-app-logs"
	defaultService       = "travel-app"
	defaultBatchSize     = 50
	defaultFlushInterval = 5 * time.Second
	defaultQueueSize     = 512
)

// Config controls Axiom HTTP ingestion for structured logs and HTTP request telemetry.
type Config struct {
	Token         string
	Dataset       string
	BaseURL       string
	Env           string
	Service       string
	BatchSize     int
	FlushInterval time.Duration
	HTTPClient    *http.Client
}

// ConfigFromEnv builds an Axiom Config from environment variables.
// Telemetry is disabled (no-op) when AXIOM_TOKEN is empty.
func ConfigFromEnv() Config {
	env := strings.TrimSpace(os.Getenv("ENV"))
	if env == "" {
		env = "development"
	}
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("AXIOM_BASE_URL")), "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	dataset := strings.TrimSpace(os.Getenv("AXIOM_DATASET"))
	if dataset == "" {
		dataset = defaultDataset
	}
	return Config{
		Token:         strings.TrimSpace(os.Getenv("AXIOM_TOKEN")),
		Dataset:       dataset,
		BaseURL:       baseURL,
		Env:           env,
		Service:       defaultService,
		BatchSize:     defaultBatchSize,
		FlushInterval: defaultFlushInterval,
	}
}

// Client asynchronously batches and sends structured events to Axiom's v1 ingest API.
type Client struct {
	cfg        Config
	httpClient *http.Client
	enabled    bool

	ch     chan map[string]any
	stopCh chan struct{}
	wg     sync.WaitGroup
	once   sync.Once
	closed atomic.Bool
}

var (
	globalMu     sync.RWMutex
	globalClient *Client
)

// NewClient creates an Axiom telemetry client. If cfg.Token is empty, the returned
// client is a no-op that never spawns a goroutine or makes network requests.
func NewClient(cfg Config) *Client {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = defaultBaseURL
	} else {
		cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	}
	if strings.TrimSpace(cfg.Dataset) == "" {
		cfg.Dataset = defaultDataset
	}
	if strings.TrimSpace(cfg.Service) == "" {
		cfg.Service = defaultService
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultBatchSize
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = defaultFlushInterval
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}

	c := &Client{
		cfg:        cfg,
		httpClient: hc,
		enabled:    strings.TrimSpace(cfg.Token) != "",
	}
	if c.enabled {
		c.ch = make(chan map[string]any, defaultQueueSize)
		c.stopCh = make(chan struct{})
		c.wg.Add(1)
		go c.run()
	}
	return c
}

// InitFromEnv initializes the package-level Axiom client from environment variables.
func InitFromEnv() *Client {
	cfg := ConfigFromEnv()
	c := NewClient(cfg)
	SetDefault(c)
	if c.enabled {
		log.Printf("telemetry: Axiom enabled (dataset=%s, env=%s, base=%s)", cfg.Dataset, cfg.Env, cfg.BaseURL)
	} else {
		log.Printf("telemetry: Axiom disabled (set AXIOM_TOKEN to enable)")
	}
	return c
}

// SetDefault installs c as the package-level telemetry client used by Log.
func SetDefault(c *Client) {
	globalMu.Lock()
	globalClient = c
	globalMu.Unlock()
}

// Enabled reports whether this client is actively shipping events to Axiom.
func (c *Client) Enabled() bool {
	return c != nil && c.enabled
}

// Emit queues a structured event for asynchronous delivery to Axiom.
// It never blocks the caller; events are dropped if the buffer is full or closed.
func (c *Client) Emit(level, event string, fields map[string]any) {
	if c == nil || !c.enabled || c.closed.Load() {
		return
	}
	payload := make(map[string]any, len(fields)+5)
	for k, v := range fields {
		payload[k] = v
	}
	payload["_time"] = time.Now().UTC().Format(time.RFC3339Nano)
	payload["level"] = level
	payload["event"] = event
	payload["service"] = c.cfg.Service
	if c.cfg.Env != "" {
		payload["env"] = c.cfg.Env
	}

	select {
	case c.ch <- payload:
	default:
		// Drop rather than blocking request paths if Axiom is unreachable or backed up.
	}
}

// Log emits a structured event to the default Axiom client (if enabled).
func Log(level, event string, fields map[string]any) {
	globalMu.RLock()
	c := globalClient
	globalMu.RUnlock()
	if c != nil {
		c.Emit(level, event, fields)
	}
}

// recordFatal logs msg, emits a fatal event to Axiom, and flushes synchronously.
func (c *Client) recordFatal(msg string) {
	log.Print(msg)
	if c != nil && c.enabled {
		c.Emit("fatal", "process.fatal", map[string]any{
			"message": strings.TrimSpace(msg),
		})
		c.Close()
	}
}

// Fatal logs a fatal message, flushes a level=fatal event to Axiom synchronously,
// and terminates the process with exit code 1 (replacing log.Fatal, which skips defers).
func Fatal(v ...any) {
	globalMu.RLock()
	c := globalClient
	globalMu.RUnlock()
	c.recordFatal(fmt.Sprint(v...))
	os.Exit(1)
}

// Fatalf logs a formatted fatal message, flushes a level=fatal event to Axiom synchronously,
// and terminates the process with exit code 1.
func Fatalf(format string, v ...any) {
	globalMu.RLock()
	c := globalClient
	globalMu.RUnlock()
	c.recordFatal(fmt.Sprintf(format, v...))
	os.Exit(1)
}

// Close flushes queued events (up to a short timeout) and stops the background worker.
func (c *Client) Close() {
	if c == nil || !c.enabled {
		return
	}
	c.once.Do(func() {
		c.closed.Store(true)
		close(c.stopCh)
		c.wg.Wait()
	})
}

func (c *Client) run() {
	defer c.wg.Done()

	ticker := time.NewTicker(c.cfg.FlushInterval)
	defer ticker.Stop()

	batch := make([]map[string]any, 0, c.cfg.BatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		toSend := make([]map[string]any, len(batch))
		copy(toSend, batch)
		batch = batch[:0]
		if err := c.sendBatch(toSend); err != nil {
			log.Printf("telemetry: axiom ingest failed (%d event(s)): %v", len(toSend), err)
		}
	}

	for {
		select {
		case ev := <-c.ch:
			batch = append(batch, ev)
			if len(batch) >= c.cfg.BatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-c.stopCh:
			for {
				select {
				case ev := <-c.ch:
					batch = append(batch, ev)
					if len(batch) >= c.cfg.BatchSize {
						flush()
					}
				default:
					flush()
					return
				}
			}
		}
	}
}

func ingestEndpoint(baseURL, dataset string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.Contains(strings.ToLower(base), ".edge.axiom.co") {
		return fmt.Sprintf("%s/v1/ingest/%s", base, dataset)
	}
	return fmt.Sprintf("%s/v1/datasets/%s/ingest", base, dataset)
}

func (c *Client) sendBatch(events []map[string]any) error {
	raw, err := json.Marshal(events)
	if err != nil {
		return err
	}

	endpoint := ingestEndpoint(c.cfg.BaseURL, c.cfg.Dataset)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// GinMiddleware logs structured HTTP request events for /api/* routes and any 4xx/5xx responses.
func (c *Client) GinMiddleware() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		start := time.Now()
		ctx.Next()

		path := ctx.Request.URL.Path
		status := ctx.Writer.Status()
		if path == "/api/telemetry" && status < 400 {
			return
		}
		if !strings.HasPrefix(path, "/api/") && status < 400 {
			return
		}

		// Pick the log level from the HTTP status and whether the handler
		// attached an error with c.Error(...). See httpLogLevel for the rules.
		hasHandlerError := len(ctx.Errors) > 0
		level := httpLogLevel(status, hasHandlerError)

		fields := map[string]any{
			"method":     ctx.Request.Method,
			"path":       path,
			"route":      ctx.FullPath(),
			"status":     status,
			"latency_ms": float64(time.Since(start).Microseconds()) / 1000.0,
			"client_ip":  ctx.ClientIP(),
			"user_agent": ctx.Request.UserAgent(),
		}
		if hasHandlerError {
			// Keep the error text for debugging, even when the level is only "warn".
			fields["error"] = ctx.Errors.String()
		}
		c.Emit(level, "http.request", fields)
	}
}

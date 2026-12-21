package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const DefaultBucket = "travel-app-confirmations"

// Store stores and retrieves uploaded travel confirmation PDFs.
type Store interface {
	Provider() string
	Bucket() string
	PutObject(ctx context.Context, key, contentType string, data []byte) error
	GetObject(ctx context.Context, key string) ([]byte, string, error)
	DeleteObject(ctx context.Context, key string) error
}

// Config configures Cloudflare R2 (prod) or MinIO (local dev), with optional local disk fallback.
type Config struct {
	Provider        string // "r2", "minio", or "local"
	Endpoint        string // e.g. "https://<account>.r2.cloudflarestorage.com" or "http://127.0.0.1:9000"
	Region          string // "auto" for R2, "us-east-1" for MinIO
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	LocalFallback   string // Local directory fallback when MinIO/R2 is not reachable in dev
	HTTPClient      *http.Client
}

// ConfigFromEnv builds storage configuration matching budget-app's R2/MinIO conventions.
func ConfigFromEnv(dataDir string) Config {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("STORAGE_PROVIDER")))
	isProd := strings.EqualFold(strings.TrimSpace(os.Getenv("ENV")), "production")
	if provider == "" {
		if isProd || strings.TrimSpace(os.Getenv("R2_ACCESS_KEY_ID")) != "" {
			provider = "r2"
		} else {
			provider = "minio"
		}
	}

	bucket := strings.TrimSpace(os.Getenv("STORAGE_BUCKET"))
	if bucket == "" {
		bucket = DefaultBucket
	}

	localFallback := filepath.Join(dataDir, "db", "uploads")
	if isProd {
		// Never silently fall back to ephemeral container disk in production.
		localFallback = ""
	}

	cfg := Config{
		Provider:      provider,
		Bucket:        bucket,
		LocalFallback: localFallback,
		HTTPClient:    &http.Client{Timeout: 20 * time.Second},
	}

	if provider == "r2" {
		accountID := strings.TrimSpace(os.Getenv("CLOUDFLARE_ACCOUNT_ID"))
		endpoint := strings.TrimSpace(os.Getenv("R2_ENDPOINT"))
		if endpoint == "" && accountID != "" {
			endpoint = fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountID)
		}
		cfg.Endpoint = strings.TrimRight(endpoint, "/")
		cfg.Region = "auto"
		cfg.AccessKeyID = strings.TrimSpace(os.Getenv("R2_ACCESS_KEY_ID"))
		cfg.SecretAccessKey = strings.TrimSpace(os.Getenv("R2_SECRET_ACCESS_KEY"))
		return cfg
	}

	// MinIO local dev defaults
	endpoint := strings.TrimSpace(os.Getenv("S3_ENDPOINT"))
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("MINIO_ENDPOINT"))
	}
	if endpoint == "" {
		endpoint = "http://127.0.0.1:9000"
	}
	ak := strings.TrimSpace(os.Getenv("MINIO_ACCESS_KEY"))
	if ak == "" {
		ak = strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID"))
	}
	if ak == "" {
		ak = "minioadmin"
	}
	sk := strings.TrimSpace(os.Getenv("MINIO_SECRET_KEY"))
	if sk == "" {
		sk = strings.TrimSpace(os.Getenv("AWS_SECRET_ACCESS_KEY"))
	}
	if sk == "" {
		sk = "minioadmin"
	}

	cfg.Endpoint = strings.TrimRight(endpoint, "/")
	cfg.Region = "us-east-1"
	cfg.AccessKeyID = ak
	cfg.SecretAccessKey = sk
	return cfg
}

// Client implements S3-compatible SigV4 storage for Cloudflare R2 and MinIO (no AWS SDK required).
type Client struct {
	cfg Config
}

// NewClient creates a new R2/MinIO storage client.
func NewClient(cfg Config) *Client {
	if cfg.Bucket == "" {
		cfg.Bucket = DefaultBucket
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{cfg: cfg}
}

func (c *Client) Provider() string { return c.cfg.Provider }
func (c *Client) Bucket() string   { return c.cfg.Bucket }

func (c *Client) s3Configured() bool {
	return c.cfg.Provider != "local" &&
		c.cfg.Endpoint != "" &&
		c.cfg.AccessKeyID != "" &&
		c.cfg.SecretAccessKey != ""
}

// PutObject uploads bytes to Cloudflare R2 / MinIO via SigV4 PUT, falling back to local disk in dev if unreachable.
func (c *Client) PutObject(ctx context.Context, key, contentType string, data []byte) error {
	key = cleanObjectKey(key)
	if key == "" {
		return errors.New("storage key is required")
	}
	if contentType == "" {
		contentType = "application/pdf"
	}

	if c.s3Configured() {
		err := c.doSigV4(ctx, http.MethodPut, key, contentType, data)
		if err == nil {
			return nil
		}
		if c.cfg.LocalFallback == "" {
			return err
		}
		// In local dev when MinIO isn't running, fall back gracefully to local disk.
	} else if c.cfg.LocalFallback == "" {
		return errors.New("object storage is not configured (set CLOUDFLARE_ACCOUNT_ID or R2_ENDPOINT, R2_ACCESS_KEY_ID, and R2_SECRET_ACCESS_KEY)")
	}

	return c.writeLocal(key, data)
}

// GetObject fetches bytes from Cloudflare R2 / MinIO via SigV4 GET, or from local disk fallback.
func (c *Client) GetObject(ctx context.Context, key string) ([]byte, string, error) {
	key = cleanObjectKey(key)
	if key == "" {
		return nil, "", errors.New("storage key is required")
	}

	if c.s3Configured() {
		data, ct, err := c.getSigV4(ctx, key)
		if err == nil {
			return data, ct, nil
		}
		if c.cfg.LocalFallback == "" {
			return nil, "", err
		}
	} else if c.cfg.LocalFallback == "" {
		return nil, "", errors.New("object storage is not configured (set CLOUDFLARE_ACCOUNT_ID or R2_ENDPOINT, R2_ACCESS_KEY_ID, and R2_SECRET_ACCESS_KEY)")
	}

	data, err := c.readLocal(key)
	if err != nil {
		return nil, "", err
	}
	return data, "application/pdf", nil
}

// DeleteObject removes an object from Cloudflare R2 / MinIO and local fallback if present.
func (c *Client) DeleteObject(ctx context.Context, key string) error {
	key = cleanObjectKey(key)
	if key == "" {
		return nil
	}
	var s3Err error
	if c.s3Configured() {
		s3Err = c.doSigV4(ctx, http.MethodDelete, key, "", nil)
	}
	if c.cfg.LocalFallback != "" {
		_ = os.Remove(filepath.Join(c.cfg.LocalFallback, filepath.FromSlash(key)))
	}
	return s3Err
}

func (c *Client) writeLocal(key string, data []byte) error {
	if c.cfg.LocalFallback == "" {
		return errors.New("local storage fallback not configured")
	}
	full := filepath.Join(c.cfg.LocalFallback, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return err
	}
	return os.WriteFile(full, data, 0600)
}

func (c *Client) readLocal(key string) ([]byte, error) {
	if c.cfg.LocalFallback == "" {
		return nil, os.ErrNotExist
	}
	full := filepath.Join(c.cfg.LocalFallback, filepath.FromSlash(key))
	return os.ReadFile(full)
}

func cleanObjectKey(key string) string {
	key = strings.TrimLeft(strings.TrimSpace(key), "/")
	if strings.Contains(key, "..") {
		return ""
	}
	return key
}

func (c *Client) objectURL(key string) (string, string, error) {
	if _, err := url.Parse(c.cfg.Endpoint); err != nil {
		return "", "", err
	}
	escapedParts := strings.Split(key, "/")
	for i, p := range escapedParts {
		escapedParts[i] = awsURIEncode(p)
	}
	canonicalURI := "/" + awsURIEncode(c.cfg.Bucket) + "/" + strings.Join(escapedParts, "/")
	fullURL := strings.TrimRight(c.cfg.Endpoint, "/") + canonicalURI
	return fullURL, canonicalURI, nil
}

func (c *Client) doSigV4(ctx context.Context, method, key, contentType string, body []byte) error {
	fullURL, canonicalURI, err := c.objectURL(key)
	if err != nil {
		return err
	}
	req, err := c.newSignedRequest(ctx, method, fullURL, canonicalURI, contentType, body)
	if err != nil {
		return err
	}
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("storage %s %s failed (HTTP %d): %s", method, key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (c *Client) getSigV4(ctx context.Context, key string) ([]byte, string, error) {
	fullURL, canonicalURI, err := c.objectURL(key)
	if err != nil {
		return nil, "", err
	}
	req, err := c.newSignedRequest(ctx, http.MethodGet, fullURL, canonicalURI, "", nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, "", fmt.Errorf("storage GET %s failed (HTTP %d): %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
	if err != nil {
		return nil, "", err
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/pdf"
	}
	return data, ct, nil
}

// newSignedRequest builds an AWS Signature Version 4 signed HTTP request compatible with Cloudflare R2 & MinIO.
func (c *Client) newSignedRequest(ctx context.Context, method, fullURL, canonicalURI, contentType string, body []byte) (*http.Request, error) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		req.ContentLength = int64(len(body))
	}

	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(body)

	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	headersToSign := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if contentType != "" {
		headersToSign["content-type"] = contentType
	}

	keys := make([]string, 0, len(headersToSign))
	for k := range headersToSign {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonicalHeaders strings.Builder
	for _, k := range keys {
		canonicalHeaders.WriteString(k)
		canonicalHeaders.WriteByte(':')
		canonicalHeaders.WriteString(strings.TrimSpace(headersToSign[k]))
		canonicalHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI,
		"", // canonical query string
		canonicalHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	region := c.cfg.Region
	if region == "" {
		region = "auto"
	}
	credentialScope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+c.cfg.SecretAccessKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.cfg.AccessKeyID, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)

	return req, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func awsURIEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.' || ch == '~' {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

package storage

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestConfigFromEnvDisablesLocalFallbackInProduction(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("STORAGE_PROVIDER", "")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "")
	t.Setenv("R2_ENDPOINT", "")
	t.Setenv("R2_ACCESS_KEY_ID", "ak")
	t.Setenv("R2_SECRET_ACCESS_KEY", "sk")

	cfg := ConfigFromEnv(t.TempDir())
	if cfg.Provider != "r2" {
		t.Fatalf("expected provider r2, got %q", cfg.Provider)
	}
	if cfg.LocalFallback != "" {
		t.Fatalf("expected LocalFallback to be empty in production, got %q", cfg.LocalFallback)
	}

	client := NewClient(cfg)
	if err := client.PutObject(context.Background(), "users/u1/test.pdf", "application/pdf", []byte("%PDF-1.4")); err == nil {
		t.Fatal("expected PutObject to fail loudly when R2 endpoint is missing in production")
	}
	if _, _, err := client.GetObject(context.Background(), "users/u1/test.pdf"); err == nil {
		t.Fatal("expected GetObject to fail loudly when R2 endpoint is missing in production")
	}
}

func TestConfigFromEnvKeepsLocalFallbackInDev(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Setenv("STORAGE_PROVIDER", "minio")
	dir := t.TempDir()

	cfg := ConfigFromEnv(dir)
	if cfg.LocalFallback == "" {
		t.Fatal("expected LocalFallback to be enabled in development")
	}
}

func TestProductionNoFallbackOnS3Error(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       io.NopCloser(strings.NewReader("r2 error")),
				Header:     make(http.Header),
			}, nil
		}),
	}

	client := NewClient(Config{
		Provider:        "r2",
		Endpoint:        "https://acct123.r2.cloudflarestorage.com",
		Region:          "auto",
		Bucket:          "travel-app-confirmations",
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		LocalFallback:   "",
		HTTPClient:      httpClient,
	})

	if err := client.PutObject(context.Background(), "users/u1/a.pdf", "application/pdf", []byte("%PDF-1.4")); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("expected HTTP 500 error without local fallback, got %v", err)
	}
	if _, _, err := client.GetObject(context.Background(), "users/u1/a.pdf"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("expected HTTP 500 error without local fallback, got %v", err)
	}
}

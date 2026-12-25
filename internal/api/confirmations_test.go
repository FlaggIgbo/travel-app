package api

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"travel-app/internal/db"
)

type spyStorage struct {
	mu      sync.Mutex
	objects map[string][]byte
	deleted []string
}

func newSpyStorage() *spyStorage {
	return &spyStorage{
		objects: make(map[string][]byte),
	}
}

func (s *spyStorage) Provider() string { return "spy" }
func (s *spyStorage) Bucket() string   { return "test-bucket" }

func (s *spyStorage) PutObject(_ context.Context, key, _ string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]byte, len(data))
	copy(cp, data)
	s.objects[key] = cp
	return nil
}

func (s *spyStorage) GetObject(_ context.Context, key string) ([]byte, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok {
		return nil, "", os.ErrNotExist
	}
	return data, "application/pdf", nil
}

func (s *spyStorage) DeleteObject(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	s.deleted = append(s.deleted, key)
	return nil
}

func TestDeleteStoredConfirmationPDF_EnforcesOwnerPrefix(t *testing.T) {
	store := newSpyStorage()
	a := &API{Storage: store}

	ownedKey := "users/user-1/confirmations/abc-ticket.pdf"
	otherKey := "users/user-2/confirmations/xyz-ticket.pdf"
	store.objects[ownedKey] = []byte("%PDF-1.4")
	store.objects[otherKey] = []byte("%PDF-1.4")

	// Cross-user key must not be deleted.
	a.deleteStoredConfirmationPDF(context.Background(), "user-1", "booking-1", otherKey)
	if _, ok := store.objects[otherKey]; !ok {
		t.Fatalf("expected cross-user object %q to remain intact", otherKey)
	}

	// Owned key must be deleted.
	a.deleteStoredConfirmationPDF(context.Background(), "user-1", "booking-1", ownedKey)
	if _, ok := store.objects[ownedKey]; ok {
		t.Fatalf("expected owned object %q to be deleted", ownedKey)
	}
	if len(store.deleted) != 1 || store.deleted[0] != ownedKey {
		t.Fatalf("expected deleted=[%q], got %v", ownedKey, store.deleted)
	}
}

func TestParseConfirmationPDF_AutoCreateFailureCleansUpUploadedPDF(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OLLAMA_API_KEY", "")

	gin.SetMode(gin.TestMode)
	store := newSpyStorage()
	a := &API{Storage: store}

	router := gin.New()
	router.POST("/api/bookings/parse-confirmation", func(c *gin.Context) {
		c.Set("user", &db.User{ID: "user-42", Name: "Alex Rivers"})
		c.Next()
	}, a.ParseConfirmationPDF)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "empty-confirmation.pdf")
	if err != nil {
		t.Fatal(err)
	}
	// Minimal PDF header with no extractable origin/destination so autoCreate fails validation.
	if _, err := part.Write([]byte("%PDF-1.4\n%%EOF\n")); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("autoCreate", "true"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/bookings/parse-confirmation", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 when autoCreate cannot extract origin/destination, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(store.objects) != 0 {
		t.Fatalf("expected failed autoCreate upload to be cleaned up, found %d remaining object(s)", len(store.objects))
	}
	if len(store.deleted) != 1 {
		t.Fatalf("expected DeleteObject to be called once on failed autoCreate, got %d call(s)", len(store.deleted))
	}
}

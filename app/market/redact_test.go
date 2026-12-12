package market

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestUpstreamErrorsNeverContainAPIKey(t *testing.T) {
	const key = "sekrit-key-1234567890"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	defer srv.Close()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	c := NewClient(key, NewCreditLimiter(610), nil, log)
	c.SetBaseURL(srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := c.FreshTimeSeries(ctx, "AAPL", "1day", 5)
	if err == nil {
		t.Fatal("expected an error from a cancelled request")
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("API key leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "apikey=%2A%2A%2A") && !strings.Contains(err.Error(), "***") {
		t.Fatalf("expected a redacted URL in error, got %v", err)
	}
}

func TestRedactKey(t *testing.T) {
	got := RedactKey("https://api.twelvedata.com/rsi?symbol=AAPL&apikey=abc")
	if strings.Contains(got, "abc") || !strings.Contains(got, "symbol=AAPL") {
		t.Fatalf("RedactKey = %q", got)
	}
}

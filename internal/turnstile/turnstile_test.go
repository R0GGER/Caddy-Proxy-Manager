package turnstile

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fakeCloudflare(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	old := VerifyURL
	VerifyURL = srv.URL
	t.Cleanup(func() { VerifyURL = old })
}

func TestVerify(t *testing.T) {
	fakeCloudflare(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch {
		case r.PostForm.Get("secret") != "s3cret":
			_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-secret"]}`))
		case r.PostForm.Get("response") == "good" && r.PostForm.Get("remoteip") == "203.0.113.7":
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
		}
	})
	ctx := context.Background()
	if err := Verify(ctx, "s3cret", "good", "203.0.113.7"); err != nil {
		t.Fatalf("valid token: %v", err)
	}
	var e *Error
	if err := Verify(ctx, "s3cret", "bad", "203.0.113.7"); !errors.As(err, &e) || e.BadSecret() {
		t.Fatalf("bad token: %v", err)
	}
	if err := Verify(ctx, "wrong", "good", "203.0.113.7"); !errors.As(err, &e) || !e.BadSecret() {
		t.Fatalf("bad secret: %v", err)
	}
	if err := Verify(ctx, "", "good", ""); !errors.As(err, &e) || !e.BadSecret() {
		t.Fatalf("empty secret: %v", err)
	}
	if err := Verify(ctx, "s3cret", "", ""); !errors.Is(err, ErrNoToken) {
		t.Fatalf("no token: %v", err)
	}
}

func TestVerifyTimeout(t *testing.T) {
	fakeCloudflare(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := Verify(ctx, "s3cret", "good", ""); err == nil {
		t.Fatal("expected an error when Cloudflare does not answer")
	}
}

package dkapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestAnonymousReads(t *testing.T) {
	t.Setenv("DEVELOPERKNOWLEDGE_API_KEY", "unused")
	t.Setenv("GOOGLE_API_KEY", "also-unused")
	t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", "ignored")
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		for _, name := range []string{"Authorization", "X-Goog-Api-Key", "X-Goog-User-Project"} {
			if req.Header.Get(name) != "" {
				t.Errorf("sent %s", name)
			}
		}
		if req.URL.Path == "/redirect" {
			http.Redirect(w, req, "https://other.invalid/", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer s.Close()
	ctx := t.Context()
	cfg := AuthConfig{Mode: AuthAnonymous, Timeout: time.Second, AllowedOrigin: s.URL, QuotaProjectID: "ignore",
		TokenSource:     func(context.Context, ...string) (oauth2.TokenSource, error) { t.Fatal("called ADC"); return nil, nil },
		CredentialsPath: func() string { t.Fatal("read ADC"); return "" },
	}
	hc, key, err := NewAuthenticatedHTTPClient(ctx, cfg)
	if err != nil || key != "" || hc.Timeout != cfg.Timeout {
		t.Fatalf("anonymous constructor: %v", err)
	}
	c := Client{HTTPClient: hc, BaseURL: s.URL}
	if _, err := c.DoGet(ctx, s.URL+"/ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DoGet(ctx, s.URL+"/redirect"); err == nil {
		t.Fatal("accepted cross-origin redirect")
	}
	c.APIKey = "conflict"
	if _, err := c.DoGet(ctx, s.URL); err == nil {
		t.Fatal("accepted conflicting client key")
	}
	for _, path := range []string{"/?key=conflict", "/?access_token=conflict", "/?bad=%ZZ"} {
		if _, err := hc.Get(s.URL + path); err == nil {
			t.Fatal("accepted unsafe query")
		}
	}
	for _, name := range []string{"Authorization", "x-goog-api-key", "x-goog-user-project"} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
		req.Header[name] = []string{"conflict"}
		if _, err := hc.Do(req); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	c.APIKey = ""
	if _, err := c.DoJSONPost(ctx, s.URL+"/v1:answerQuery", nil); err == nil {
		t.Fatal("accepted anonymous POST")
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d", calls.Load())
	}
	if _, err := NewADCHTTPClient(ctx, cfg); err == nil {
		t.Fatal("accepted anonymous mode for ADC")
	}
	cfg.Mode = AuthMode(99)
	if _, _, err := NewAuthenticatedHTTPClient(ctx, cfg); err == nil {
		t.Fatal("accepted unknown mode")
	}
}

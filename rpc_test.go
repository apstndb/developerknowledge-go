package dkapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRPCDetails(t *testing.T) {
	const info = `{"@type":"type.googleapis.com/google.rpc.ErrorInfo","domain":"developerknowledge.googleapis.com","reason":"UNAUTHENTICATED_IP_RATE_LIMIT_EXCEEDED","metadata":{"quota_limit":"read"}}`
	for _, tc := range []struct {
		delay, header string
		want          time.Duration
	}{
		{"60.125s", "2", 60125 * time.Millisecond},
		{"0.000000001s", "", time.Nanosecond},
		{"1s", "3", 3 * time.Second},
		{"-2s", "3", 3 * time.Second},
		{"1m2s", "3", 3 * time.Second},
		{"9223372037s", "3", 3 * time.Second},
		{"", "", 0},
	} {
		t.Run(tc.delay, func(t *testing.T) {
			body := `{"error":{"code":429,"message":"busy","details":[false,{"@type":"other","retryDelay":"3600s"},` + info + `,{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"` + tc.delay + `"}]}}`
			resp := &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {tc.header}}, Body: io.NopCloser(strings.NewReader(body))}
			_, err := CheckResponse(resp)
			var details *ErrorInfo
			if !errors.As(err, &details) || details.Domain != "developerknowledge.googleapis.com" || details.Reason != "UNAUTHENTICATED_IP_RATE_LIMIT_EXCEEDED" || details.Metadata["quota_limit"] != "read" {
				t.Fatalf("details: %#v", details)
			}
			var rl *RateLimitError
			if !errors.As(err, &rl) || rl.RetryAfter != tc.want || IsBisectableDocumentError(err) {
				t.Fatalf("error = %v, want fatal 429 with delay %s", err, tc.want)
			}
		})
	}
}

func TestRPCErrorInfoDoesNotHideAPIError(t *testing.T) {
	body := `{"error":{"message":"auth required","status":"UNAUTHENTICATED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"ANONYMOUS_ANSWER_QUERY_NOT_PERMITTED","domain":"developerknowledge.googleapis.com"}]}}`
	_, err := CheckResponse(&http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(body))})
	var info *ErrorInfo
	var api *APIError
	if !errors.As(err, &api) || api.Code != 401 || !errors.As(err, &info) || info.Reason != "ANONYMOUS_ANSWER_QUERY_NOT_PERMITTED" {
		t.Fatalf("error: %#v", err)
	}
}

func TestRetryInfoLongWait(t *testing.T) {
	calls := 0
	c := Client{MaxRetries: 2, HTTPClient: &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		body := `{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"86400s"}]}}`
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := c.DoGet(ctx, DefaultV1BaseURL+"/documents/a")
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 24*time.Hour || calls != 1 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}

type recordingBatchWaiter struct{ counts []int }

func (w *recordingBatchWaiter) Wait(ctx context.Context) error {
	return w.WaitBatch(ctx, 0)
}

func (w *recordingBatchWaiter) WaitBatch(_ context.Context, n int) error {
	w.counts = append(w.counts, n)
	return nil
}

func TestBatchWaiterCountsEachAttempt(t *testing.T) {
	var waiter recordingBatchWaiter
	c := Client{Limiter: &waiter, MaxRetries: 1, HTTPClient: &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		code, body := 200, `{"documents":[]}`
		switch len(waiter.counts) {
		case 1:
			code, body = 429, `{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"0.001s"}]}}`
		case 2:
			code, body = 404, `{"error":{"code":404,"status":"NOT_FOUND","message":"missing"}}`
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	if _, err := c.BatchGetDocumentsPartial(t.Context(), []string{"documents/a", "documents/a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DoGet(t.Context(), DefaultV1BaseURL+"/documents/a"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(waiter.counts, []int{2, 2, 1, 1, 0}) {
		t.Fatalf("attempt weights (0 for ordinary Wait): %v", waiter.counts)
	}
}

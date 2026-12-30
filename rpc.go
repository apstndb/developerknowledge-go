package dkapi

import (
	"encoding/json"
	"strings"
	"time"
)

// ErrorInfo carries the service's google.rpc.ErrorInfo, when present.
// Use errors.As to inspect it alongside the underlying *APIError or
// *RateLimitError. Metadata is not included in the error string.
type ErrorInfo struct {
	Reason   string
	Domain   string
	Metadata map[string]string
	cause    error
}

func (e *ErrorInfo) Error() string {
	if e.cause == nil {
		return e.Reason
	}
	return e.cause.Error()
}
func (e *ErrorInfo) Unwrap() error { return e.cause }

// Decode details independently: a malformed or unfamiliar Any must not
// suppress a later retry hint, or change the HTTP status classification.
func rpcDetails(raw json.RawMessage) (*ErrorInfo, time.Duration) {
	var details []json.RawMessage
	if json.Unmarshal(raw, &details) != nil {
		return nil, 0
	}
	var info *ErrorInfo
	var delay time.Duration
	for _, detail := range details {
		var kind struct {
			Type string `json:"@type"`
		}
		if json.Unmarshal(detail, &kind) != nil {
			continue
		}
		switch kind.Type {
		case "type.googleapis.com/google.rpc.RetryInfo":
			var retry struct {
				Delay string `json:"retryDelay"`
			}
			if json.Unmarshal(detail, &retry) == nil {
				delay = max(delay, retryDelay(retry.Delay))
			}
		case "type.googleapis.com/google.rpc.ErrorInfo":
			var entry ErrorInfo
			if info == nil && json.Unmarshal(detail, &entry) == nil && entry.Reason != "" {
				info = &entry
			}
		}
	}
	return info, delay
}

// Protobuf JSON durations use seconds with up to nine fractional digits,
// not Go's compound duration syntax. ParseDuration checks for overflow.
func retryDelay(s string) time.Duration {
	seconds, ok := strings.CutSuffix(s, "s")
	whole, frac, dot := strings.Cut(seconds, ".")
	if !ok || whole == "" || (dot && (frac == "" || len(frac) > 9)) {
		return 0
	}
	for _, c := range whole + frac {
		if c < '0' || c > '9' {
			return 0
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return d
}

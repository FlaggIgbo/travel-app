package telemetry

import "testing"

func TestHTTPLogLevel(t *testing.T) {
	tests := []struct {
		name            string
		status          int
		hasHandlerError bool
		want            string
	}{
		{"plain success", 200, false, "info"},
		{"redirect", 302, false, "info"},
		{"success but handler error", 200, true, "error"},
		{"client error", 404, false, "warn"},
		{"client error with handler error (422 missing fields)", 422, true, "warn"},
		{"unauthorized", 401, false, "warn"},
		{"lower bound of 4xx", 400, true, "warn"},
		{"upper bound of 4xx", 499, true, "warn"},
		{"server error", 500, false, "error"},
		{"bad gateway with handler error", 502, true, "error"},
		{"upper bound of 5xx", 599, false, "error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := httpLogLevel(tc.status, tc.hasHandlerError)
			if got != tc.want {
				t.Fatalf("httpLogLevel(%d, %v) = %q, want %q", tc.status, tc.hasHandlerError, got, tc.want)
			}
		})
	}
}

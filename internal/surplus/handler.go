package surplus

import (
	"context"
	"encoding/json"
	"net/http"
)

// Provider supplies the current surplus Status, reusing cached scrape data when fresh
// and falling back to an on-demand inverter scrape when stale.
type Provider interface {
	SurplusStatus(ctx context.Context) Status
}

// NewHandler returns an http.Handler serving GET/HEAD requests for the surplus JSON endpoint.
// Returns HTTP 200 OK when telemetry is fresh and HTTP 503 Service Unavailable when stale/unavailable.
func NewHandler(provider Provider) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		st := provider.SurplusStatus(r.Context())

		body, err := json.Marshal(st)
		if err != nil {
			http.Error(w, "failed to encode surplus status", http.StatusInternalServerError)
			return
		}
		body = append(body, '\n')

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if st.Stale {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(body)
	})
}

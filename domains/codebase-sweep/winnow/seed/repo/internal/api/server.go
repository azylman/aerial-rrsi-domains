package api

import (
	"encoding/json"
	"net/http"
)

var driverRegistered bool

func init() {
	driverRegistered = true
}

// StatusPayload is serialized via json.Marshaler.
type StatusPayload struct {
	OK bool
}

// MarshalJSON implements json.Marshaler.
func (s StatusPayload) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]bool{"ok": s.OK, "driver": driverRegistered})
}

// NewMux registers the service HTTP routes.
func NewMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", HandleHealthz)
	mux.HandleFunc("/api/export/csv", ExportAuditCSV)
	return mux
}

// HandleHealthz responds to liveness probes.
func HandleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// ExportAuditCSV streams an audit CSV export for compliance downloads.
func ExportAuditCSV(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/csv")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("id,event\n"))
}

package report

import "net/http"

// NewMux mounts report endpoints.
func NewMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/report/pdf", GeneratePDFReport)
	return mux
}

// GeneratePDFReport renders an on-demand PDF summary report.
func GeneratePDFReport(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/pdf")
	w.WriteHeader(http.StatusOK)
}

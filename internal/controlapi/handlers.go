package controlapi

import (
	"encoding/json"
	"net/http"
)

func writeOK(w http.ResponseWriter, items any) {
	writeJSON(w, http.StatusOK, ResponseEnvelope{Status: "ok", Items: items})
}

func writeError(w http.ResponseWriter, status int, code string, message string) {
	writeJSON(w, status, ResponseEnvelope{Status: "error", Error: &APIError{Code: code, Message: message}})
}

func writeErrorWithItems(w http.ResponseWriter, status int, code string, message string, items any) {
	writeJSON(w, status, ResponseEnvelope{Status: "error", Items: items, Error: &APIError{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, status int, payload ResponseEnvelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

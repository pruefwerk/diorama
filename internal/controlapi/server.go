package controlapi

import (
	"diorama/internal/core"
	"diorama/internal/runtime"
	"net/http"
)

type Server struct {
	runtime     *runtime.Runtime
	mux         *http.ServeMux
	bearerToken string
}

type Option func(*Server)

func WithBearerToken(token string) Option {
	return func(s *Server) {
		s.bearerToken = token
	}
}

func NewServer(rt *runtime.Runtime, options ...Option) *Server {
	s := &Server{runtime: rt, mux: http.NewServeMux()}
	for _, option := range options {
		option(s)
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeOK(w, map[string]bool{"alive": true})
	})
	s.mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		checks := s.runtime.ReadinessChecks()
		if checks.Ready {
			writeOK(w, map[string]any{"checks": checks})
			return
		}
		writeErrorWithItems(w, http.StatusServiceUnavailable, "not_ready", "simulator is not ready", map[string]any{"checks": checks})
	})
	s.mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		writeMetrics(w, s.runtime)
	})
	s.mux.HandleFunc("POST /sim/reset", s.protect(func(w http.ResponseWriter, _ *http.Request) {
		if err := s.runtime.Bootstrap(); err != nil {
			writeError(w, http.StatusConflict, "reset_failed", err.Error())
			return
		}
		writeOK(w, map[string]string{"result": "reset"})
	}))
	s.mux.HandleFunc("GET /sim/gateways", s.protect(func(w http.ResponseWriter, _ *http.Request) {
		writeOK(w, s.runtime.GatewaySnapshots())
	}))
	s.mux.HandleFunc("GET /sim/gateways/{gatewayId}", s.protect(func(w http.ResponseWriter, r *http.Request) {
		snapshot, ok := s.runtime.GatewaySnapshot(r.PathValue("gatewayId"))
		if !ok {
			writeError(w, http.StatusNotFound, "unknown_gateway", "gateway not found")
			return
		}
		writeOK(w, snapshot)
	}))
	s.mux.HandleFunc("POST /sim/gateways/{gatewayId}/online", s.protect(func(w http.ResponseWriter, r *http.Request) {
		s.gatewayLifecycle(w, r, core.EventGatewayOnline, nil, http.StatusOK)
	}))
	s.mux.HandleFunc("POST /sim/gateways/{gatewayId}/offline", s.protect(func(w http.ResponseWriter, r *http.Request) {
		s.gatewayLifecycle(w, r, core.EventGatewayOffline, nil, http.StatusOK)
	}))
	s.mux.HandleFunc("POST /sim/gateways/{gatewayId}/remove", s.protect(func(w http.ResponseWriter, r *http.Request) {
		s.gatewayLifecycle(w, r, core.EventGatewayRemove, nil, http.StatusOK)
	}))
	s.mux.HandleFunc("POST /sim/gateways/{gatewayId}/reboot", s.protect(func(w http.ResponseWriter, r *http.Request) {
		if err := s.runtime.CanDispatchEvents(); err != nil {
			writeError(w, http.StatusConflict, "gateway_event_rejected", err.Error())
			return
		}
		gatewayID := r.PathValue("gatewayId")
		snapshot, ok := s.runtime.GatewaySnapshot(gatewayID)
		if !ok {
			writeError(w, http.StatusNotFound, "unknown_gateway", "gateway not found")
			return
		}
		switch snapshot.Lifecycle {
		case string(core.LifecycleRemoved):
			writeGatewayRemoved(w)
			return
		case string(core.LifecycleRebooting):
			writeError(w, http.StatusConflict, "gateway_rebooting", "gateway is already rebooting")
			return
		case string(core.LifecycleOffline):
			if !s.runtime.Config().Runtime.Control.AllowOfflineReboot {
				writeError(w, http.StatusConflict, "gateway_offline", "gateway must be online to reboot")
				return
			}
		}
		s.gatewayLifecycle(w, r, core.EventGatewayReboot, &core.RebootRequest{Source: "control-api", AllowOffline: s.runtime.Config().Runtime.Control.AllowOfflineReboot}, http.StatusAccepted)
	}))
	s.mux.HandleFunc("GET /sim/journal", s.protect(func(w http.ResponseWriter, _ *http.Request) {
		writeOK(w, s.runtime.JournalEntries())
	}))
	s.mux.HandleFunc("GET /sim/assertions", s.protect(func(w http.ResponseWriter, _ *http.Request) {
		writeOK(w, s.runtime.AssertionResults())
	}))
}

func (s *Server) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.bearerToken != "" && r.Header.Get("Authorization") != "Bearer "+s.bearerToken {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		next(w, r)
	}
}

func (s *Server) gatewayLifecycle(w http.ResponseWriter, r *http.Request, kind core.EventKind, reboot *core.RebootRequest, successStatus int) {
	if err := s.runtime.CanDispatchEvents(); err != nil {
		writeError(w, http.StatusConflict, "gateway_event_rejected", err.Error())
		return
	}
	gatewayID := r.PathValue("gatewayId")
	snapshot, ok := s.runtime.GatewaySnapshot(gatewayID)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown_gateway", "gateway not found")
		return
	}
	if snapshot.Lifecycle == string(core.LifecycleRemoved) {
		writeGatewayRemoved(w)
		return
	}
	result, err := s.runtime.DispatchGatewayEvent(r.Context(), gatewayID, core.Event{Kind: kind, GatewayID: gatewayID, Reboot: reboot})
	if err != nil {
		writeError(w, http.StatusConflict, "gateway_event_rejected", err.Error())
		return
	}
	if result.Err != nil {
		writeError(w, http.StatusConflict, "gateway_event_rejected", result.Err.Error())
		return
	}
	snapshot, _ = s.runtime.GatewaySnapshot(gatewayID)
	writeJSON(w, successStatus, ResponseEnvelope{Status: "ok", Items: snapshot})
}

func writeGatewayRemoved(w http.ResponseWriter) {
	writeError(w, http.StatusGone, "gateway_removed", "gateway has been removed")
}

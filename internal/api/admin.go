package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/tetedu/tuitio-backend/internal/reconcile"
)

// adminReconcile holds the dependencies for the admin reconcile endpoint. It
// is set via WithAdminReconcile; if not set, the endpoint returns 503.
type adminReconcile struct {
	esc  reconcile.EscrowSource
	repo reconcile.Repo
	key  string // bearer token; empty disables auth
}

// WithAdminReconcile attaches the escrow source, reconcile repo, and bearer
// token that the POST /admin/reconcile/grants/{id} endpoint requires.
func (s *Server) WithAdminReconcile(esc reconcile.EscrowSource, repo reconcile.Repo, key string) *Server {
	s.admin = &adminReconcile{esc: esc, repo: repo, key: key}
	return s
}

// requireAdminKey checks the Authorization: Bearer <key> header. It writes a
// 401 and returns false if the key is wrong or missing.
func (s *Server) requireAdminKey(w http.ResponseWriter, r *http.Request) bool {
	if s.admin == nil || s.admin.key == "" {
		return true
	}
	auth := r.Header.Get("Authorization")
	token := strings.TrimPrefix(auth, "Bearer ")
	if token != s.admin.key {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (s *Server) reconcileGrant(w http.ResponseWriter, r *http.Request) {
	if s.admin == nil {
		http.Error(w, "admin reconcile not configured", http.StatusServiceUnavailable)
		return
	}
	if !s.requireAdminKey(w, r) {
		return
	}

	raw := r.PathValue("id")
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		http.Error(w, "invalid grant id", http.StatusBadRequest)
		return
	}

	report, err := reconcile.RunGrant(r.Context(), s.admin.esc, s.admin.repo, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(report)
}

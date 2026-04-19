package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// GET /funds?category=&amc=
func (s *Server) handleListFunds(w http.ResponseWriter, r *http.Request) {
	category := r.URL.Query().Get("category")
	amc := r.URL.Query().Get("amc")
	schemes, err := s.Schemes.List(r.Context(), category, amc)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(schemes),
		"funds": schemes,
	})
}

// GET /funds/{code}
func (s *Server) handleGetFund(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	scheme, err := s.Schemes.Get(r.Context(), code)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "fund not found", "")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error", err.Error())
		return
	}
	latest, err := s.NAV.Latest(r.Context(), code)
	body := map[string]any{
		"fund_code":           scheme.Code,
		"fund_name":           scheme.Name,
		"amc":                 scheme.AMC,
		"category":            scheme.Category,
		"scheme_category_raw": scheme.SchemeCategoryRaw,
	}
	if err == nil && latest != nil {
		body["current_nav"] = latest.NAV
		body["last_updated"] = latest.Date.Format("2006-01-02")
	}
	writeJSON(w, http.StatusOK, body)
}

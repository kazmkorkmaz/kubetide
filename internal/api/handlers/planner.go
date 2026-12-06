package handlers

import (
	"net/http"

	"github.com/kubetide/kubetide/internal/planner"
)

type PlannerHandler struct{}

func NewPlannerHandler() *PlannerHandler { return &PlannerHandler{} }

func (h *PlannerHandler) Calculate(w http.ResponseWriter, r *http.Request) {
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	rancherManaged := r.URL.Query().Get("rancher") == "true"
	rancherVersion := r.URL.Query().Get("rancher_version")

	if from == "" || to == "" {
		jsonError(w, "from and to query parameters are required", http.StatusBadRequest)
		return
	}

	plan, err := planner.Calculate(r.Context(), from, to, rancherManaged, rancherVersion)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonOK(w, plan)
}

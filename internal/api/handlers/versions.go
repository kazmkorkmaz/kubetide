package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/kubetide/kubetide/internal/k8s"
)

type VersionHandler struct{}

func NewVersionHandler() *VersionHandler { return &VersionHandler{} }

// GetAll returns stable/latest for every supported distro.
func (h *VersionHandler) GetAll(w http.ResponseWriter, r *http.Request) {
	out := map[string]k8s.VersionInfo{}
	for _, d := range []string{k8s.DistroRKE2, k8s.DistroK3s, k8s.DistroK0s, k8s.DistroK8s} {
		out[d] = k8s.GetVersionInfo(d)
	}
	jsonOK(w, out)
}

// Get returns stable/latest for one distro (rke2, k3s, k0s, k8s).
func (h *VersionHandler) Get(w http.ResponseWriter, r *http.Request) {
	jsonOK(w, k8s.GetVersionInfo(chi.URLParam(r, "distro")))
}

func (h *VersionHandler) ListReleases(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	versions, err := k8s.GetAvailableVersions(ctx, chi.URLParam(r, "distro"))
	if err != nil {
		jsonError(w, "failed to fetch versions: "+err.Error(), http.StatusBadGateway)
		return
	}
	jsonOK(w, versions)
}

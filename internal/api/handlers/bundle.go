package handlers

import (
	"net/http"

	"github.com/kubetide/kubetide/internal/bundle"
)

type BundleHandler struct{}

func NewBundleHandler() *BundleHandler { return &BundleHandler{} }

func (h *BundleHandler) Generate(w http.ResponseWriter, r *http.Request) {
	version := r.URL.Query().Get("version")
	bundleType := r.URL.Query().Get("type")
	registry := r.URL.Query().Get("registry")
	arch := r.URL.Query().Get("arch")

	if version == "" {
		jsonError(w, "version is required", http.StatusBadRequest)
		return
	}
	if bundleType == "" {
		bundleType = "image_list"
	}

	result, err := bundle.Generate(r.Context(), bundle.Request{
		Version:    version,
		BundleType: bundleType,
		Registry:   registry,
		Arch:       arch,
	})
	if err != nil {
		jsonError(w, "bundle generation failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// if download=true, serve as file download
	if r.URL.Query().Get("download") == "true" {
		w.Header().Set("Content-Type", result.ContentType)
		w.Header().Set("Content-Disposition", "attachment; filename="+result.Filename)
		w.Write([]byte(result.Content)) //nolint:errcheck
		return
	}

	jsonOK(w, result)
}

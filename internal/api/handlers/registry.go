package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kubetide/kubetide/internal/bundle"
	"github.com/kubetide/kubetide/internal/registry"
	"github.com/kubetide/kubetide/internal/store"
)

type RegistryHandler struct {
	store *store.Store
}

func NewRegistryHandler(s *store.Store) *RegistryHandler {
	return &RegistryHandler{store: s}
}

func (h *RegistryHandler) List(w http.ResponseWriter, r *http.Request) {
	regs, err := h.store.ListRegistries()
	if err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, regs)
}

type createRegistryRequest struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	Insecure bool   `json:"insecure"`
}

func (h *RegistryHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createRegistryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	if req.Name == "" || req.URL == "" {
		jsonError(w, "name and url are required", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(req.URL, "http") {
		req.URL = "https://" + req.URL
	}

	reg := &store.Registry{
		ID:       uuid.NewString(),
		Name:     req.Name,
		URL:      req.URL,
		Username: req.Username,
		Password: req.Password,
		Insecure: req.Insecure,
	}
	if err := h.store.CreateRegistry(reg); err != nil {
		jsonError(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
	jsonOK(w, reg)
}

func (h *RegistryHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.store.DeleteRegistry(id); err != nil {
		jsonError(w, "db error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *RegistryHandler) Check(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	version := r.URL.Query().Get("version")
	arch := r.URL.Query().Get("arch")

	if version == "" {
		jsonError(w, "version is required", http.StatusBadRequest)
		return
	}
	if arch == "" {
		arch = "amd64"
	}

	reg, err := h.store.GetRegistry(id)
	if err != nil {
		jsonError(w, "registry not found", http.StatusNotFound)
		return
	}

	// fetch image list
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	bundleResult, err := bundle.Generate(ctx, bundle.Request{
		Version:    version,
		BundleType: "image_list",
		Arch:       arch,
	})
	if err != nil {
		jsonError(w, "failed to fetch image list: "+err.Error(), http.StatusBadGateway)
		return
	}

	// parse images from plain text result
	var images []string
	for _, line := range strings.Split(bundleResult.Content, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			images = append(images, line)
		}
	}

	client := registry.NewClient(reg.URL, reg.Username, reg.Password, reg.Insecure)
	result := client.CheckImages(ctx, images)
	jsonOK(w, result)
}

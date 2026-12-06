package bundle

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/template"
)

// RKE2 publishes image lists at GitHub releases
const imageListURLTemplate = "https://github.com/rancher/rke2/releases/download/%s/rke2-images.linux-%s.txt"
const kdmURLTemplate = "https://releases.rancher.com/kontainer-driver-metadata/release-v%s/data.json"

type Request struct {
	Version    string // e.g. v1.31.0+rke2r1
	BundleType string // hauler | crane_script | skopeo_script | image_list | kdm_info
	Registry   string // target registry (for scripts)
	Arch       string // amd64 | arm64
}

type Result struct {
	Type         string        `json:"type"`
	Content      string        `json:"content"`
	ContentType  string        `json:"content_type"`
	Filename     string        `json:"filename"`
	ImageCount   int           `json:"image_count"`
	DownloadURLs []DownloadURL `json:"download_urls"`
}

type DownloadURL struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

func Generate(ctx context.Context, req Request) (*Result, error) {
	if req.Arch == "" {
		req.Arch = "amd64"
	}

	images, err := fetchImageList(ctx, req.Version, req.Arch)
	if err != nil {
		// fallback to known core images if we can't fetch
		images = coreImages(req.Version)
	}

	switch req.BundleType {
	case "hauler":
		return generateHauler(req, images)
	case "crane_script":
		return generateCraneScript(req, images)
	case "skopeo_script":
		return generateSkopeoScript(req, images)
	case "image_list":
		return generateImageList(req, images)
	case "kdm_info":
		return generateKDMInfo(req)
	default:
		return generateImageList(req, images)
	}
}

func fetchImageList(ctx context.Context, version, arch string) ([]string, error) {
	url := fmt.Sprintf(imageListURLTemplate, version, arch)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching image list from %s", resp.StatusCode, url)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var images []string
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			// strip docker.io/ prefix for cleanliness
			line = strings.TrimPrefix(line, "docker.io/")
			images = append(images, line)
		}
	}
	return images, nil
}

func coreImages(version string) []string {
	// minimal core images known for RKE2
	tag := rke2Tag(version)
	return []string{
		fmt.Sprintf("rancher/rke2-upgrade:%s", tag),
		fmt.Sprintf("rancher/rke2-runtime:%s", tag),
		"rancher/pause:3.6",
	}
}

// rke2Tag converts v1.31.0+rke2r1 → v1.31.0-rke2r1 (Docker tag format)
func rke2Tag(version string) string {
	return strings.ReplaceAll(version, "+", "-")
}

func generateHauler(req Request, images []string) (*Result, error) {
	const tmpl = `apiVersion: content.hauler.cattle.io/v1alpha1
kind: Images
metadata:
  name: rke2-{{ .Version }}
  annotations:
    kubecase.io/generated: "true"
    kubecase.io/arch: "{{ .Arch }}"
spec:
  images:
{{- range .Images }}
    - name: {{ . }}
{{- end }}
`
	t := template.Must(template.New("hauler").Parse(tmpl))
	var buf bytes.Buffer
	err := t.Execute(&buf, map[string]interface{}{
		"Version": rke2Tag(req.Version),
		"Arch":    req.Arch,
		"Images":  images,
	})
	if err != nil {
		return nil, err
	}

	return &Result{
		Type:         "hauler",
		Content:      buf.String(),
		ContentType:  "application/yaml",
		Filename:     fmt.Sprintf("rke2-%s-hauler.yaml", rke2Tag(req.Version)),
		ImageCount:   len(images),
		DownloadURLs: haulerDownloadURLs(req.Version),
	}, nil
}

func generateCraneScript(req Request, images []string) (*Result, error) {
	reg := req.Registry
	if reg == "" {
		reg = "registry.example.com"
	}

	var sb strings.Builder
	sb.WriteString("#!/usr/bin/env bash\n")
	sb.WriteString("# KubeCase generated crane push script\n")
	sb.WriteString(fmt.Sprintf("# RKE2 version: %s | arch: %s\n", req.Version, req.Arch))
	sb.WriteString("# Requires: crane (https://github.com/google/go-containerregistry)\n\n")
	sb.WriteString("set -euo pipefail\n\n")
	sb.WriteString(fmt.Sprintf("REGISTRY=\"${REGISTRY:-%s}\"\n\n", reg))
	sb.WriteString("echo \"Syncing RKE2 images to $REGISTRY ...\"\n\n")

	for _, img := range images {
		sb.WriteString(fmt.Sprintf("crane copy \"%s\" \"$REGISTRY/%s\"\n", img, img))
	}

	sb.WriteString("\necho \"Done. Synced ")
	sb.WriteString(fmt.Sprintf("%d images to $REGISTRY\"", len(images)))
	sb.WriteString("\n")

	return &Result{
		Type:         "crane_script",
		Content:      sb.String(),
		ContentType:  "text/x-shellscript",
		Filename:     fmt.Sprintf("rke2-%s-crane-push.sh", rke2Tag(req.Version)),
		ImageCount:   len(images),
		DownloadURLs: haulerDownloadURLs(req.Version),
	}, nil
}

func generateSkopeoScript(req Request, images []string) (*Result, error) {
	reg := req.Registry
	if reg == "" {
		reg = "registry.example.com"
	}

	var sb strings.Builder
	sb.WriteString("#!/usr/bin/env bash\n")
	sb.WriteString("# KubeCase generated skopeo sync script\n")
	sb.WriteString(fmt.Sprintf("# RKE2 version: %s | arch: %s\n", req.Version, req.Arch))
	sb.WriteString("# Requires: skopeo (https://github.com/containers/skopeo)\n\n")
	sb.WriteString("set -euo pipefail\n\n")
	sb.WriteString(fmt.Sprintf("REGISTRY=\"${REGISTRY:-%s}\"\n", reg))
	sb.WriteString("# Set to true for self-signed certs\n")
	sb.WriteString("INSECURE=\"${INSECURE:-false}\"\n\n")
	sb.WriteString("tls_flag=\"\"\n")
	sb.WriteString("[[ \"$INSECURE\" == \"true\" ]] && tls_flag=\"--dest-tls-verify=false\"\n\n")
	sb.WriteString("echo \"Syncing RKE2 images to $REGISTRY ...\"\n\n")

	for _, img := range images {
		src := "docker://" + img
		dst := fmt.Sprintf("docker://$REGISTRY/%s", img)
		sb.WriteString(fmt.Sprintf("skopeo copy %s $tls_flag \\\n  \"%s\" \\\n  \"%s\"\n\n", "--multi-arch all", src, dst))
	}

	sb.WriteString(fmt.Sprintf("echo \"Done. Synced %d images to $REGISTRY\"\n", len(images)))

	return &Result{
		Type:         "skopeo_script",
		Content:      sb.String(),
		ContentType:  "text/x-shellscript",
		Filename:     fmt.Sprintf("rke2-%s-skopeo-sync.sh", rke2Tag(req.Version)),
		ImageCount:   len(images),
		DownloadURLs: haulerDownloadURLs(req.Version),
	}, nil
}

func generateImageList(req Request, images []string) (*Result, error) {
	content := fmt.Sprintf("# RKE2 image list for %s (%s)\n", req.Version, req.Arch)
	content += fmt.Sprintf("# Generated by KubeCase | %d images\n\n", len(images))
	content += strings.Join(images, "\n") + "\n"

	return &Result{
		Type:         "image_list",
		Content:      content,
		ContentType:  "text/plain",
		Filename:     fmt.Sprintf("rke2-%s-images-%s.txt", rke2Tag(req.Version), req.Arch),
		ImageCount:   len(images),
		DownloadURLs: haulerDownloadURLs(req.Version),
	}, nil
}

func generateKDMInfo(req Request) (*Result, error) {
	// KDM is per Rancher version, not RKE2 version. Provide guidance.
	content := fmt.Sprintf(`# KDM (Kontainer Driver Metadata) for RKE2 %s
#
# KDM is tied to the Rancher version, not directly to RKE2.
# Download the appropriate KDM data.json based on your Rancher version:
#
#   Rancher 2.9.x:
#     curl -LO https://releases.rancher.com/kontainer-driver-metadata/release-v2.9/data.json
#
#   Rancher 2.10.x:
#     curl -LO https://releases.rancher.com/kontainer-driver-metadata/release-v2.10/data.json
#
#   Rancher 2.11.x:
#     curl -LO https://releases.rancher.com/kontainer-driver-metadata/release-v2.11/data.json
#
# For air-gapped environments, copy data.json to each Rancher server and configure:
#   CATTLE_RKE_METADATA_URL=file:///var/lib/rancher-data/driver-metadata/data.json
#
# Without Rancher (standalone RKE2), KDM is not required.
`, req.Version)

	return &Result{
		Type:        "kdm_info",
		Content:     content,
		ContentType: "text/plain",
		Filename:    "kdm-info.txt",
		ImageCount:  0,
		DownloadURLs: []DownloadURL{
			{Label: "KDM Rancher 2.9", URL: "https://releases.rancher.com/kontainer-driver-metadata/release-v2.9/data.json"},
			{Label: "KDM Rancher 2.10", URL: "https://releases.rancher.com/kontainer-driver-metadata/release-v2.10/data.json"},
			{Label: "KDM Rancher 2.11", URL: "https://releases.rancher.com/kontainer-driver-metadata/release-v2.11/data.json"},
		},
	}, nil
}

func haulerDownloadURLs(version string) []DownloadURL {
	tag := rke2Tag(version)
	base := fmt.Sprintf("https://github.com/rancher/rke2/releases/download/%s", version)
	return []DownloadURL{
		{Label: "Image list (amd64)", URL: fmt.Sprintf("%s/rke2-images.linux-amd64.txt", base)},
		{Label: "Image list (arm64)", URL: fmt.Sprintf("%s/rke2-images.linux-arm64.txt", base)},
		{Label: "All images (amd64)", URL: fmt.Sprintf("%s/rke2-images-all.linux-amd64.txt", base)},
		{Label: "RKE2 tarball (amd64)", URL: fmt.Sprintf("%s/rke2.linux-amd64.tar.gz", base)},
		{Label: "RKE2 install script", URL: "https://get.rke2.io"},
		{Label: "Release notes", URL: fmt.Sprintf("https://github.com/rancher/rke2/releases/tag/%s", tag)},
	}
}

package registry

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type ImageCheck struct {
	Image  string `json:"image"`
	Exists bool   `json:"exists"`
	Error  string `json:"error,omitempty"`
}

type CheckResult struct {
	Registry    string       `json:"registry"`
	TotalImages int          `json:"total_images"`
	Present     int          `json:"present"`
	Missing     int          `json:"missing"`
	Errors      int          `json:"errors"`
	Images      []ImageCheck `json:"images"`
}

type RegistryClient struct {
	baseURL  string
	username string
	password string
	client   *http.Client
}

func NewClient(registryURL, username, password string, insecure bool) *RegistryClient {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure}, //nolint:gosec
	}
	return &RegistryClient{
		baseURL:  strings.TrimRight(registryURL, "/"),
		username: username,
		password: password,
		client:   &http.Client{Transport: tr, Timeout: 10 * time.Second},
	}
}

// CheckImages checks if all given images exist in the registry.
// Images should be in the format "repo/name:tag"
func (c *RegistryClient) CheckImages(ctx context.Context, images []string) *CheckResult {
	result := &CheckResult{
		Registry:    c.baseURL,
		TotalImages: len(images),
	}

	for _, img := range images {
		check := c.checkImage(ctx, img)
		result.Images = append(result.Images, check)
		if check.Error != "" {
			result.Errors++
		} else if check.Exists {
			result.Present++
		} else {
			result.Missing++
		}
	}

	return result
}

func (c *RegistryClient) checkImage(ctx context.Context, image string) ImageCheck {
	repo, tag := splitImageRef(image)
	if tag == "" {
		tag = "latest"
	}

	url := fmt.Sprintf("%s/v2/%s/manifests/%s", c.baseURL, repo, tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return ImageCheck{Image: image, Error: err.Error()}
	}

	req.Header.Set("Accept", strings.Join([]string{
		"application/vnd.docker.distribution.manifest.v2+json",
		"application/vnd.oci.image.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
		"application/vnd.oci.image.index.v1+json",
	}, ","))

	// try with auth if credentials provided
	if c.username != "" {
		req.SetBasicAuth(c.username, c.password)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return ImageCheck{Image: image, Error: err.Error()}
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		return ImageCheck{Image: image, Exists: true}
	case http.StatusUnauthorized:
		// try bearer auth
		wwwAuth := resp.Header.Get("Www-Authenticate")
		if wwwAuth != "" {
			token, err := c.getBearerToken(ctx, wwwAuth, repo)
			if err != nil {
				return ImageCheck{Image: image, Error: "auth failed: " + err.Error()}
			}
			return c.checkWithToken(ctx, url, image, token)
		}
		return ImageCheck{Image: image, Error: "unauthorized — check credentials"}
	case http.StatusNotFound:
		return ImageCheck{Image: image, Exists: false}
	default:
		return ImageCheck{Image: image, Error: fmt.Sprintf("unexpected status %d", resp.StatusCode)}
	}
}

func (c *RegistryClient) checkWithToken(ctx context.Context, url, image, token string) ImageCheck {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return ImageCheck{Image: image, Error: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json,application/vnd.oci.image.manifest.v1+json")

	resp, err := c.client.Do(req)
	if err != nil {
		return ImageCheck{Image: image, Error: err.Error()}
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		return ImageCheck{Image: image, Exists: true}
	case http.StatusNotFound:
		return ImageCheck{Image: image, Exists: false}
	default:
		return ImageCheck{Image: image, Error: fmt.Sprintf("status %d", resp.StatusCode)}
	}
}

func (c *RegistryClient) getBearerToken(ctx context.Context, wwwAuth, repo string) (string, error) {
	// Parse: Bearer realm="...",service="...",scope="..."
	realm, service, _ := parseBearerChallenge(wwwAuth)
	if realm == "" {
		return "", fmt.Errorf("cannot parse WWW-Authenticate: %s", wwwAuth)
	}

	tokenURL := fmt.Sprintf("%s?service=%s&scope=repository:%s:pull", realm, service, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL, nil)
	if err != nil {
		return "", err
	}
	if c.username != "" {
		req.SetBasicAuth(c.username, c.password)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", err
	}
	if result.Token != "" {
		return result.Token, nil
	}
	return result.AccessToken, nil
}

func parseBearerChallenge(header string) (realm, service, scope string) {
	header = strings.TrimPrefix(header, "Bearer ")
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.TrimSpace(kv[0])
		val := strings.Trim(strings.TrimSpace(kv[1]), `"`)
		switch key {
		case "realm":
			realm = val
		case "service":
			service = val
		case "scope":
			scope = val
		}
	}
	return
}

func splitImageRef(image string) (repo, tag string) {
	// Handle registry prefix: registry.example.com/repo/name:tag
	// We already stripped the registry URL, so image = repo/name:tag
	if idx := strings.LastIndex(image, ":"); idx >= 0 && !strings.Contains(image[idx:], "/") {
		return image[:idx], image[idx+1:]
	}
	return image, "latest"
}

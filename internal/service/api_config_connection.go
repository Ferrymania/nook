package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	tmdbDefaultBaseURL   = "https://api.themoviedb.org/3"
	openAIDefaultBaseURL = "https://api.openai.com/v1"
)

// TestConnection can verify a saved key before the provider is enabled.
func (s *APIConfigService) TestConnection(ctx context.Context, provider string) (string, error) {
	cfg, err := s.Resolve(ctx, provider)
	if err != nil {
		return "error", err
	}
	if !cfg.Found {
		return "error", errors.New("API configuration not found")
	}

	client := &http.Client{Timeout: 10 * time.Second}
	endpoint := "/models"
	var name, fallback string
	switch provider {
	case "tmdb":
		name, fallback = "TMDb", cmp.Or(strings.TrimRight(s.tmdbProxy, "/"), tmdbDefaultBaseURL)
		endpoint = "/configuration"
		client.Transport = NewExternalTransport()
	case "openai":
		name, fallback = "OpenAI", openAIDefaultBaseURL
	case "deepseek":
		name, fallback = "DeepSeek", "https://api.deepseek.com"
	case "siliconflow":
		name, fallback = "SiliconFlow", "https://api.siliconflow.cn/v1"
	default:
		return "unknown", fmt.Errorf("no test implemented for provider: %s", provider)
	}
	if cfg.APIKey == "" {
		return "error", errors.New("API key is required")
	}

	base := cmp.Or(strings.TrimRight(cfg.BaseURL, "/"), fallback)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+endpoint, nil)
	if err != nil {
		return "error", err
	}
	if provider == "tmdb" {
		req.URL.RawQuery = "api_key=" + url.QueryEscape(cfg.APIKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		// The request URL in a transport error can contain the TMDb key.
		if e, ok := err.(*url.Error); ok {
			err = e.Err
		}
		return "error", fmt.Errorf("%s connection failed: %w", name, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return "success", nil
	case http.StatusUnauthorized:
		return "invalid", errors.New("invalid API key")
	default:
		return "error", fmt.Errorf("%s API returned status %d", name, resp.StatusCode)
	}
}

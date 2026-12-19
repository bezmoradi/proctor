package avatars

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

const (
	callTimeout  = 2 * time.Second
	maxBodyBytes = 64 << 10
)

type Client struct {
	base *url.URL
	http *http.Client
}

func New() (*Client, error) {
	raw := os.Getenv("AVATARS_URL")
	if raw == "" {
		return nil, errors.New("AVATARS_URL is required: the base URL of the avatar service")
	}
	base, err := webURL(raw)
	if err != nil {
		return nil, fmt.Errorf("AVATARS_URL %q: %w", raw, err)
	}
	return &Client{base: base, http: &http.Client{Timeout: callTimeout}}, nil
}

func (c *Client) URL(ctx context.Context, userID string) (string, error) {
	target := c.base.JoinPath("v1", "avatars", userID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", fmt.Errorf("avatar request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("avatar service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("avatar service answered %d", resp.StatusCode)
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&body); err != nil {
		return "", fmt.Errorf("avatar service answer: %w", err)
	}
	if body.URL == "" {
		return "", errors.New("avatar service answered no url")
	}
	if _, err := webURL(body.URL); err != nil {
		return "", fmt.Errorf("avatar service answered url %q: %w", body.URL, err)
	}
	return body.URL, nil
}

func webURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("not an absolute http or https URL")
	}
	return u, nil
}

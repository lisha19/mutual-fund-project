package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Limiter is the subset of ratelimit.Limiter that the client needs — defined
// as an interface to keep this package free of a direct ratelimit import.
type Limiter interface {
	Wait(ctx context.Context) error
}

type Client struct {
	baseURL string
	http    *http.Client
	rl      Limiter
	logger  zerolog.Logger
}

type Option func(*Client)

func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

func New(baseURL string, rl Limiter, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        10,
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     90 * time.Second,
			},
		},
		rl:     rl,
		logger: log.With().Str("component", "mfapi").Logger(),
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// List fetches the master list of schemes.
func (c *Client) List(ctx context.Context) ([]ListEntry, error) {
	body, err := c.doWithRetries(ctx, c.baseURL+"/mf")
	if err != nil {
		return nil, err
	}
	var out []ListEntry
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode list: %w", err)
	}
	return out, nil
}

// NAV fetches the full history + metadata for one scheme.
func (c *Client) NAV(ctx context.Context, code string) (*NAVResponse, error) {
	body, err := c.doWithRetries(ctx, c.baseURL+"/mf/"+code)
	if err != nil {
		return nil, err
	}
	var out NAVResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode nav: %w", err)
	}
	return &out, nil
}

// doWithRetries issues a single request through the rate limiter, retrying on
// transient errors with exponential backoff and honoring Retry-After on 429.
func (c *Client) doWithRetries(ctx context.Context, url string) ([]byte, error) {
	const maxAttempts = 5
	var lastErr error
	backoff := 500 * time.Millisecond
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := c.rl.Wait(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "mutual-fund-analytics/0.1")
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			c.logger.Warn().Err(err).Int("attempt", attempt).Str("url", url).Msg("mfapi.transport_err")
			if err := sleep(ctx, backoff); err != nil {
				return nil, err
			}
			backoff *= 2
			continue
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK:
			return body, readErr
		case resp.StatusCode == http.StatusTooManyRequests:
			wait := parseRetryAfter(resp.Header.Get("Retry-After"))
			if wait <= 0 {
				wait = backoff
			}
			c.logger.Warn().Int("attempt", attempt).Dur("retry_after", wait).Msg("mfapi.429")
			if err := sleep(ctx, wait); err != nil {
				return nil, err
			}
			backoff *= 2
			continue
		case resp.StatusCode >= 500:
			lastErr = fmt.Errorf("mfapi %d: %s", resp.StatusCode, truncate(string(body), 200))
			if err := sleep(ctx, backoff); err != nil {
				return nil, err
			}
			backoff *= 2
			continue
		default:
			return nil, fmt.Errorf("mfapi %d: %s", resp.StatusCode, truncate(string(body), 200))
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("mfapi: exhausted retries")
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func parseRetryAfter(h string) time.Duration {
	if h == "" {
		return 0
	}
	if n, err := strconv.Atoi(h); err == nil {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		return time.Until(t)
	}
	return 0
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

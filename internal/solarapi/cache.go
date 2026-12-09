package solarapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// ttlCache is a small goroutine-safe single-value cache with a configurable TTL.
type ttlCache[T any] struct {
	mu  sync.Mutex
	val T
	ok  bool
	at  time.Time
}

func (c *ttlCache[T]) get(ttl time.Duration) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ok && ttl > 0 && time.Since(c.at) < ttl {
		return c.val, true
	}
	var zero T
	return zero, false
}

func (c *ttlCache[T]) stale() (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ok {
		return c.val, true
	}
	var zero T
	return zero, false
}

func (c *ttlCache[T]) set(v T) {
	c.mu.Lock()
	c.val = v
	c.ok = true
	c.at = time.Now()
	c.mu.Unlock()
}

func (c *Client) isEndpointSkipped(path string) bool {
	c.skipMu.Lock()
	defer c.skipMu.Unlock()
	return c.skippedEndpoints[path]
}

func (c *Client) markEndpointSkipped(path string) {
	c.skipMu.Lock()
	if c.skippedEndpoints == nil {
		c.skippedEndpoints = make(map[string]bool)
	}
	c.skippedEndpoints[path] = true
	c.skipMu.Unlock()
}

// getInternalJSON fetches and decodes a GEN24 internal JSON endpoint.
// When auth is true, Digest authentication is used and HTTP 401 returns ErrInternalAPIUnauthorized.
// When optional is true, HTTP 404/403 (and 401 on unauthenticated endpoints) permanently marks
// the endpoint skipped for this process lifetime to avoid wasted round trips on future refreshes.
func getInternalJSON[T any](ctx context.Context, c *Client, path string, auth bool, optional bool) (T, error) {
	var zero T
	if optional && c.isEndpointSkipped(path) {
		return zero, errOptionalEndpointSkipped
	}

	var (
		body       []byte
		statusCode int
		err        error
	)
	if auth {
		body, statusCode, err = c.doGetDigest(ctx, path)
	} else {
		body, statusCode, err = c.doGet(ctx, path)
	}
	if err != nil {
		return zero, err
	}

	if optional {
		if statusCode == http.StatusNotFound || statusCode == http.StatusForbidden || (!auth && statusCode == http.StatusUnauthorized) {
			c.markEndpointSkipped(path)
			return zero, errOptionalEndpointSkipped
		}
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return zero, fmt.Errorf("%s: %w", path, ErrInternalAPIUnauthorized)
	}
	if statusCode != http.StatusOK {
		return zero, fmt.Errorf("GET %s: unexpected HTTP status %d", path, statusCode)
	}

	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		return zero, fmt.Errorf("decode %s: %w", path, err)
	}
	return out, nil
}

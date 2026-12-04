// Package client is the HTTP transport for the Dokploy tRPC-OpenAPI API.
//
// Requests are built from plain maps by the generated resources; response
// types come from oapi-codegen (zz_generated.go) and are only used to decode.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"golang.org/x/time/rate"
)

const (
	DefaultMaxAttempts    = 5
	maxBackoff            = 30 * time.Second
	DefaultRequestTimeout = 5 * time.Minute
)

type Config struct {
	URL       string
	APIKey    string
	UserAgent string
	// MaxRequestsPerMinute <= 0 disables the client-side limiter.
	MaxRequestsPerMinute int64
	MaxAttempts          int
	HTTPClient           *http.Client
	// BaseBackoff is the first retry delay when the server sends no Retry-After.
	BaseBackoff time.Duration
}

type Client struct {
	baseURL     string
	apiKey      string
	userAgent   string
	http        *http.Client
	limiter     *rate.Limiter
	maxAttempts int
	baseBackoff time.Duration
}

func New(cfg Config) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(cfg.URL, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid Dokploy URL %q: expected something like https://dokploy.example.com", cfg.URL)
	}
	if cfg.APIKey == "" {
		return nil, errors.New("missing Dokploy API key")
	}
	base := strings.TrimSuffix(u.String(), "/api")
	c := &Client{
		baseURL:     base + "/api",
		apiKey:      cfg.APIKey,
		userAgent:   cfg.UserAgent,
		http:        cfg.HTTPClient,
		maxAttempts: cfg.MaxAttempts,
		baseBackoff: cfg.BaseBackoff,
	}
	if c.http == nil {
		c.http = &http.Client{}
	}
	if c.maxAttempts <= 0 {
		c.maxAttempts = DefaultMaxAttempts
	}
	if c.baseBackoff <= 0 {
		c.baseBackoff = time.Second
	}
	if c.userAgent == "" {
		c.userAgent = "terraform-provider-dokploy/dev"
	}
	if cfg.MaxRequestsPerMinute > 0 {
		perSecond := rate.Limit(float64(cfg.MaxRequestsPerMinute) / 60)
		burst := max(int(cfg.MaxRequestsPerMinute/10), 1)
		c.limiter = rate.NewLimiter(perSecond, burst)
	}
	return c, nil
}

// Query calls a tRPC query procedure (GET with flat query parameters).
func (c *Client) Query(ctx context.Context, procedure string, params map[string]string, out any) error {
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	raw, err := c.do(ctx, http.MethodGet, procedure, q, nil)
	if err != nil {
		return err
	}
	return decode(procedure, raw, out)
}

// Mutate calls a tRPC mutation procedure (POST with a JSON body).
func (c *Client) Mutate(ctx context.Context, procedure string, body any, out any) error {
	if body == nil {
		body = map[string]any{}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encoding %s request: %w", procedure, err)
	}
	raw, err := c.do(ctx, http.MethodPost, procedure, nil, payload)
	if err != nil {
		return err
	}
	return decode(procedure, raw, out)
}

// QueryRaw and MutateRaw return the undecoded body, for callers that need
// both a typed view and the raw JSON (hooks, full-replace updates).
func (c *Client) QueryRaw(ctx context.Context, procedure string, params map[string]string) ([]byte, error) {
	var raw json.RawMessage
	err := c.Query(ctx, procedure, params, &raw)
	return raw, err
}

func (c *Client) MutateRaw(ctx context.Context, procedure string, body any) ([]byte, error) {
	var raw json.RawMessage
	err := c.Mutate(ctx, procedure, body, &raw)
	return raw, err
}

func decode(procedure string, raw []byte, out any) error {
	if out == nil {
		return nil
	}
	if rm, ok := out.(*json.RawMessage); ok {
		*rm = append((*rm)[:0], raw...)
		return nil
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decoding %s response: %w", procedure, err)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, procedure string, query url.Values, body []byte) ([]byte, error) {
	ctx = tflog.MaskMessageStrings(ctx, c.apiKey)
	ctx = tflog.MaskAllFieldValuesStrings(ctx, c.apiKey)
	ctx = tflog.MaskFieldValuesWithFieldKeys(ctx, SensitiveLogKeys...)

	endpoint := c.baseURL + "/" + procedure
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var lastErr error
	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		if c.limiter != nil {
			if err := c.limiter.Wait(ctx); err != nil {
				return nil, err
			}
		}
		raw, resp, err := c.send(ctx, method, endpoint, procedure, attempt, body)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			if attempt < c.maxAttempts && retryableNetErr(method, err) {
				wait := c.backoff(attempt, nil)
				tflog.Warn(ctx, "Dokploy API network error, retrying", map[string]any{"procedure": procedure, "error": err.Error(), "wait": wait.String()})
				if err := sleep(ctx, wait); err != nil {
					return nil, err
				}
				continue
			}
			return nil, lastErr
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return raw, nil
		}
		apiErr := parseAPIError(procedure, resp.StatusCode, raw)
		lastErr = apiErr
		if attempt < c.maxAttempts && retryableStatus(method, resp.StatusCode) {
			wait := c.backoff(attempt, resp.Header)
			tflog.Warn(ctx, "Dokploy API returned a retryable status, retrying", map[string]any{"procedure": procedure, "status": resp.StatusCode, "wait": wait.String()})
			if err := sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		return nil, apiErr
	}
	return nil, lastErr
}

// send performs one attempt. A context without a deadline gets
// DefaultRequestTimeout, so a hung server cannot block forever while a
// caller with its own deadline (deploys) may wait longer.
func (c *Client) send(ctx context.Context, method, endpoint, procedure string, attempt int, body []byte) ([]byte, *http.Response, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultRequestTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	// tRPC-OpenAPI only parses the body when the content type matches exactly.
	if body != nil {
		req.Header["Content-Type"] = []string{"application/json"}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("User-Agent", c.userAgent)

	fields := map[string]any{"method": method, "procedure": procedure, "attempt": attempt}
	if tflog.IsTrace(ctx) && body != nil {
		fields["request_body"] = RedactJSON(body)
	}
	tflog.Debug(ctx, "Dokploy API request", fields)

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("calling %s: %w", procedure, err)
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s response: %w", procedure, err)
	}
	respFields := map[string]any{"procedure": procedure, "status": resp.StatusCode, "duration_ms": time.Since(start).Milliseconds()}
	if tflog.IsTrace(ctx) {
		respFields["response_body"] = RedactJSON(raw)
	}
	tflog.Debug(ctx, "Dokploy API response", respFields)
	return raw, resp, nil
}

// Mutations are not idempotent: a 502/503 may come after the server already
// ran them, so only 429 (rejected before running) is retried for them.
func retryableStatus(method string, code int) bool {
	if code == http.StatusTooManyRequests {
		return true
	}
	return method == http.MethodGet && (code == http.StatusBadGateway || code == http.StatusServiceUnavailable)
}

// Mutations are only retried when the request provably never reached the
// server; otherwise a create could run twice.
func retryableNetErr(method string, err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	if method != http.MethodGet {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func (c *Client) backoff(attempt int, h http.Header) time.Duration {
	if d, ok := RetryAfter(h, time.Now()); ok {
		return min(d, 5*time.Minute)
	}
	d := c.baseBackoff << (attempt - 1)
	d = min(d, maxBackoff)
	jitter := time.Duration(rand.Int64N(int64(d)/4 + 1))
	return d + jitter
}

// RetryAfter reads Retry-After, or X-Retry-After as sent by better-auth's
// rate limiter, in either delta-seconds or HTTP-date form.
func RetryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	if h == nil {
		return 0, false
	}
	for _, name := range []string{"Retry-After", "X-Retry-After"} {
		v := strings.TrimSpace(h.Get(name))
		if v == "" {
			continue
		}
		if secs, err := strconv.ParseFloat(v, 64); err == nil && secs >= 0 {
			return time.Duration(secs * float64(time.Second)), true
		}
		if t, err := http.ParseTime(v); err == nil {
			return max(t.Sub(now), 0), true
		}
	}
	return 0, false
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

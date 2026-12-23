// Package api provides HTTP clients for Atlassian Cloud APIs.
//
// This package implements clients for:
//   - Jira Cloud REST API v3
//   - Jira Agile REST API v1 (for sprints/boards)
//   - Confluence Cloud REST API v2 (for most operations)
//   - Confluence Cloud REST API v1 (for archive, move)
//
// All API calls use OAuth 2.0 Bearer token authentication. Tokens are
// automatically retrieved from the system keyring based on the configured host.
//
// Example usage:
//
//	client, err := api.NewClientFromConfig()
//	if err != nil {
//	    return err
//	}
//	jira := api.NewJiraService(client)
//	issue, err := jira.GetIssue(ctx, "TEST-123")
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/enthus-appdev/atl-cli/internal/auth"
	"github.com/enthus-appdev/atl-cli/internal/config" // used for config.Config
)

const (
	// AtlassianAPIURL is the base URL for Atlassian cloud API requests.
	// All Atlassian Cloud REST APIs are accessed through this gateway.
	AtlassianAPIURL = "https://api.atlassian.com"

	// DefaultTimeout is the default HTTP client timeout for API requests.
	DefaultTimeout = 30 * time.Second

	// DefaultJiraAPIVersion is the Jira platform REST API version atl addresses
	// unless a caller selects another one. v3 is the version that speaks ADF,
	// which every atl command that writes issue content depends on.
	DefaultJiraAPIVersion = "3"

	// Retry configuration for transient failures
	maxRetries     = 3
	initialBackoff = 500 * time.Millisecond
	maxBackoff     = 10 * time.Second
)

// SupportedJiraAPIVersions lists the Jira platform REST API versions atl will
// address. v2 and v3 expose the same resources and differ in how they represent
// rich text: v2 takes and returns wiki markup, v3 takes and returns ADF. Reading
// through v2 is the way to get a plain-text description without an ADF walk.
var SupportedJiraAPIVersions = []string{"2", "3"}

// isDebug returns true if debug logging is enabled via ATL_DEBUG=1 environment variable.
func isDebug() bool {
	return os.Getenv("ATL_DEBUG") == "1"
}

// debugLog prints debug information to stderr if ATL_DEBUG=1 is set.
func debugLog(format string, args ...interface{}) {
	if isDebug() {
		fmt.Fprintf(os.Stderr, "[DEBUG] "+format+"\n", args...)
	}
}

// isRetryableStatus returns true if the HTTP status code indicates a transient error.
// Retryable: 429 (rate limit), 500, 502, 503, 504 (server errors).
func isRetryableStatus(statusCode int) bool {
	return statusCode == 429 || statusCode >= 500
}

// neverSent reports whether err shows that no connection was made, so that the
// server cannot have seen the request.
func neverSent(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// maybeProcessed marks the failure of a write that the server may have carried
// out although no usable answer arrived.
func maybeProcessed(err error) error {
	return fmt.Errorf("%w\nThe request was sent once and may have been carried out: check before running the command again", err)
}

// calculateBackoff returns the backoff duration for the given attempt (0-indexed).
// Uses exponential backoff: 500ms, 1s, 2s, capped at maxBackoff.
func calculateBackoff(attempt int) time.Duration {
	backoff := initialBackoff * (1 << attempt) // 2^attempt * initialBackoff
	if backoff > maxBackoff {
		backoff = maxBackoff
	}
	return backoff
}

// Client is an HTTP client for Atlassian APIs.
type Client struct {
	httpClient *http.Client
	hostname   string
	cloudID    string
	tokens     *auth.TokenSet
	config     *config.Config
}

// ClientOption configures the API client.
type ClientOption func(*Client)

// WithTimeout sets the HTTP client timeout.
func WithTimeout(timeout time.Duration) ClientOption {
	return func(c *Client) {
		c.httpClient.Timeout = timeout
	}
}

// NewClient creates a new API client for the given hostname.
func NewClient(hostname string, opts ...ClientOption) (*Client, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	tokens, err := auth.GetToken(hostname)
	if err != nil {
		return nil, fmt.Errorf("failed to get tokens: %w", err)
	}
	if tokens == nil {
		return nil, fmt.Errorf("not authenticated. Run 'atl auth login' first")
	}

	hostConfig := cfg.GetHost(hostname)
	if hostConfig == nil {
		return nil, fmt.Errorf("no configuration found for host %s", hostname)
	}

	client := &Client{
		httpClient: &http.Client{Timeout: DefaultTimeout},
		hostname:   hostname,
		cloudID:    hostConfig.CloudID,
		tokens:     tokens,
		config:     cfg,
	}

	for _, opt := range opts {
		opt(client)
	}

	return client, nil
}

// NewClientFromConfig creates a new API client using the current host from config.
func NewClientFromConfig() (*Client, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	hostname := cfg.InvocationHost()
	if hostname == "" {
		return nil, fmt.Errorf("no host configured. Run 'atl auth login' first")
	}

	return NewClient(hostname)
}

// Hostname returns the configured hostname.
func (c *Client) Hostname() string {
	return c.hostname
}

// CloudID returns the cloud ID for the host.
func (c *Client) CloudID() string {
	return c.cloudID
}

// MissingScopes returns required OAuth scopes absent from the stored token.
func (c *Client) MissingScopes(required ...string) []string {
	granted := make(map[string]struct{}, len(c.tokens.Scopes))
	for _, scope := range c.tokens.Scopes {
		granted[scope] = struct{}{}
	}
	missing := make([]string, 0, len(required))
	for _, scope := range required {
		if _, ok := granted[scope]; !ok {
			missing = append(missing, scope)
		}
	}
	return missing
}

// JiraGatewayBaseURL returns the cloud gateway root for this Jira site.
func (c *Client) JiraGatewayBaseURL() string {
	return fmt.Sprintf("%s/ex/jira/%s", AtlassianAPIURL, c.cloudID)
}

// JiraBaseURL returns the base URL for Jira API requests.
func (c *Client) JiraBaseURL() string {
	return c.JiraGatewayBaseURL() + "/rest/api/" + DefaultJiraAPIVersion
}

// JiraBaseURLVersion returns the base URL for a specific Jira platform REST API
// version. Only versions in SupportedJiraAPIVersions are accepted; since the
// version is interpolated into the URL, an unchecked value ("3/../../..")
// escapes the Jira REST namespace entirely, bypassing any caller path-level guard.
func (c *Client) JiraBaseURLVersion(version string) (string, error) {
	if err := ValidateJiraAPIVersion(version); err != nil {
		return "", err
	}
	return c.JiraGatewayBaseURL() + "/rest/api/" + version, nil
}

// ValidateJiraAPIVersion reports whether version names a Jira platform REST API
// version atl will address.
func ValidateJiraAPIVersion(version string) error {
	if slices.Contains(SupportedJiraAPIVersions, version) {
		return nil
	}
	return fmt.Errorf("unsupported Jira API version %q; supported: %s",
		version, strings.Join(SupportedJiraAPIVersions, ", "))
}

// ConfluenceBaseURL returns the base URL for Confluence API requests.
// Defaults to v2 API which is used for most operations.
func (c *Client) ConfluenceBaseURL() string {
	return c.ConfluenceBaseURLV2()
}

// ConfluenceBaseURLV2 returns the v2 API URL for Confluence.
func (c *Client) ConfluenceBaseURLV2() string {
	return fmt.Sprintf("%s/ex/confluence/%s/wiki/api/v2", AtlassianAPIURL, c.cloudID)
}

// AgileBaseURL returns the base URL for Jira Agile (Software) API requests.
func (c *Client) AgileBaseURL() string {
	return fmt.Sprintf("%s/ex/jira/%s/rest/agile/1.0", AtlassianAPIURL, c.cloudID)
}

// ConfluenceBaseURLV1 returns the v1 API URL for Confluence.
// Used for endpoints that don't exist in v2 (archive, move).
func (c *Client) ConfluenceBaseURLV1() string {
	return fmt.Sprintf("%s/ex/confluence/%s/wiki/rest/api", AtlassianAPIURL, c.cloudID)
}

// ensureValidToken checks if the access token is expired and refreshes it if needed.
// This is called automatically before each request.
func (c *Client) ensureValidToken(ctx context.Context) error {
	if c.tokens == nil || !c.tokens.IsExpired() {
		return nil
	}

	// Token is expired, try to refresh. Resolve credentials via the shared
	// resolver (env > keychain > config) so auto-refresh works for keychain-only
	// users, not just those with env vars or a config file.
	var configID, configSecret string
	if c.config != nil && c.config.OAuth != nil {
		configID, configSecret = c.config.OAuth.ClientID, c.config.OAuth.ClientSecret
	}
	clientID, clientSecret, _ := auth.ResolveClientCredentials(configID, configSecret)

	if clientID == "" || clientSecret == "" {
		return fmt.Errorf("access token expired and cannot refresh: OAuth credentials not configured\nRun 'atl auth login', or provide credentials via ATLASSIAN_CLIENT_ID/SECRET, 'atl auth set-credentials', or 'atl auth setup'")
	}

	newTokens, err := auth.RefreshAccessToken(ctx, c.hostname, &auth.RefreshConfig{
		ClientID:     clientID,
		ClientSecret: clientSecret,
	})
	if err != nil {
		return fmt.Errorf("failed to refresh expired token: %w", err)
	}

	c.tokens = newTokens
	return nil
}

// Request makes an HTTP request to the API.
// If the access token is expired, it will automatically attempt to refresh it.
// Automatically retries on transient failures (429, 5xx) with exponential backoff.
// A POST can create something, so it is repeated only when the server has not
// processed it: after a 429 or when no connection was made.
func (c *Client) Request(ctx context.Context, method, path string, body interface{}, result interface{}) error {
	return c.request(ctx, method, path, body, result, method != http.MethodPost)
}

// request is Request for a caller that knows whether repeating is safe.
func (c *Client) request(ctx context.Context, method, path string, body, result interface{}, repeatable bool) error {
	// Ensure we have a valid token before making the request
	if err := c.ensureValidToken(ctx); err != nil {
		return err
	}

	// Marshal body once so we can retry with the same content
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("failed to marshal request body: %w", err)
		}
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			backoff := calculateBackoff(attempt - 1)
			debugLog("Retry %d/%d after %v", attempt, maxRetries, backoff)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
		}

		var bodyReader io.Reader
		if bodyBytes != nil {
			bodyReader = bytes.NewReader(bodyBytes)
		}

		req, err := http.NewRequestWithContext(ctx, method, path, bodyReader)
		if err != nil {
			return fmt.Errorf("failed to create request: %w", err)
		}

		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.tokens.AccessToken))
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		debugLog("%s %s", method, path)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			debugLog("Request failed: %v", err)
			lastErr = fmt.Errorf("request failed: %w", err)
			if !repeatable && !neverSent(err) {
				return maybeProcessed(lastErr)
			}
			continue // Retry on network errors
		}

		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			err = fmt.Errorf("failed to read response: %w", err)
			if !repeatable {
				err = maybeProcessed(err)
			}
			return err
		}

		debugLog("Response: %d %s (%d bytes)", resp.StatusCode, resp.Status, len(respBody))

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			// Success
			if result != nil && len(respBody) > 0 {
				if err := json.Unmarshal(respBody, result); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}
			}
			return nil
		}

		if !repeatable && resp.StatusCode >= 500 {
			debugLog("Error body: %s", string(respBody))
			return maybeProcessed(&APIError{
				StatusCode: resp.StatusCode,
				Status:     resp.Status,
				Body:       string(respBody),
			})
		}

		// Check if error is retryable
		if isRetryableStatus(resp.StatusCode) && attempt < maxRetries {
			debugLog("Retryable error %d, will retry", resp.StatusCode)
			lastErr = &APIError{
				StatusCode: resp.StatusCode,
				Status:     resp.Status,
				Body:       string(respBody),
			}
			continue
		}

		// Non-retryable error or max retries exceeded
		debugLog("Error body: %s", string(respBody))
		return &APIError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Body:       string(respBody),
		}
	}

	// All retries exhausted
	return fmt.Errorf("max retries exceeded: %w", lastErr)
}

// Get makes a GET request.
func (c *Client) Get(ctx context.Context, path string, result interface{}) error {
	return c.Request(ctx, http.MethodGet, path, nil, result)
}

// Post makes a POST request.
func (c *Client) Post(ctx context.Context, path string, body interface{}, result interface{}) error {
	return c.Request(ctx, http.MethodPost, path, body, result)
}

// Put makes a PUT request.
func (c *Client) Put(ctx context.Context, path string, body interface{}, result interface{}) error {
	return c.Request(ctx, http.MethodPut, path, body, result)
}

// Delete makes a DELETE request.
func (c *Client) Delete(ctx context.Context, path string) error {
	return c.Request(ctx, http.MethodDelete, path, nil, nil)
}

// PostMultipart makes a multipart/form-data POST request for file uploads.
// The file at filePath is sent as the form field specified by fieldName.
func (c *Client) PostMultipart(ctx context.Context, urlPath, fieldName, filePath string, result interface{}) error {
	if err := c.ensureValidToken(ctx); err != nil {
		return err
	}

	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	part, err := writer.CreateFormFile(fieldName, filepath.Base(filePath))
	if err != nil {
		return fmt.Errorf("failed to create form file: %w", err)
	}

	if _, err := io.Copy(part, f); err != nil {
		return fmt.Errorf("failed to write file content: %w", err)
	}

	if err := writer.Close(); err != nil {
		return fmt.Errorf("failed to finalize multipart form: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlPath, &buf)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.tokens.AccessToken))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Atlassian-Token", "no-check")

	debugLog("POST %s (multipart)", urlPath)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	debugLog("Response: %d %s (%d bytes)", resp.StatusCode, resp.Status, len(respBody))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Body:       string(respBody),
		}
	}

	if result != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, result); err != nil {
			return fmt.Errorf("failed to parse response: %w", err)
		}
	}

	return nil
}

// GetRaw makes a GET request and returns raw bytes (for file downloads).
// Returns the content, content-type, and any error.
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, string, error) {
	if err := c.ensureValidToken(ctx); err != nil {
		return nil, "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.tokens.AccessToken))

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", &APIError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Body:       string(body),
		}
	}

	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read response: %w", err)
	}

	contentType := resp.Header.Get("Content-Type")
	return content, contentType, nil
}

// APIError represents an error response from the API.
type APIError struct {
	StatusCode int
	Status     string
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API error: %s (status %d): %s", e.Status, e.StatusCode, e.Body)
}

// BuildQueryString builds a URL query string from parameters.
func BuildQueryString(params map[string]string) string {
	if len(params) == 0 {
		return ""
	}
	values := url.Values{}
	for k, v := range params {
		if v != "" {
			values.Set(k, v)
		}
	}
	if len(values) == 0 {
		return ""
	}
	return "?" + values.Encode()
}

// JoinPath joins path segments properly.
func JoinPath(base string, paths ...string) string {
	result := strings.TrimSuffix(base, "/")
	for _, p := range paths {
		result = result + "/" + strings.TrimPrefix(p, "/")
	}
	return result
}

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/oapi-codegen/nullable"
	"github.com/rawtreedb/rawtree-sdk-go"
)

// RawtreeClient is the API client shared between provider and resources. It
// is a thin wrapper on the RawTree Go SDK, which sends the requests.
//
// The API key (rt_...) is bound to one organization, cluster and default
// database. It can manage databases, tables, API keys and workflows, and it is
// the credential that AWS ingestion pipelines send data with.
type RawtreeClient struct {
	APIKey       string
	APIURL       string
	Organization string
	Database     string
	// Project is only used by rawtree_supabase_cdc_ingestion, which passes it
	// to the supabase-etl worker image unchanged.
	Project string
	// SDK has the generated operations, for resources that move to typed calls.
	SDK *rawtree.Client
}

// APIError is a non-2xx response from the RawTree API.
type APIError = rawtree.APIError

// IsNotFound reports whether err is a 404 from the RawTree API.
func IsNotFound(err error) bool {
	return rawtree.IsNotFound(err)
}

// IsAPIError reports whether err is an API response with this status and message.
// Some endpoints return the same status for different missing objects.
func IsAPIError(err error, status int, message string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == status && apiErr.Message == message
}

// UserAgent is the SDK option that every SDK client of the provider uses.
var UserAgent = rawtree.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
	req.Header.Set("User-Agent", "terraform-provider-rawtree")
	return nil
})

// New creates a new RawtreeClient.
func New(apiKey, apiURL, org, database, project string) *RawtreeClient {
	apiURL = strings.TrimRight(apiURL, "/")
	// ponytail: rawtree.New fails only on a bad ClientOption, and UserAgent cannot fail.
	sdk, _ := rawtree.New(apiURL, apiKey, UserAgent)
	return &RawtreeClient{
		APIKey:       apiKey,
		APIURL:       apiURL,
		Organization: org,
		Database:     database,
		Project:      project,
		SDK:          sdk,
	}
}

// Check returns the error of a typed SDK call: the API error, or an error
// when a 2xx response has no JSON body that the SDK could decode.
func Check(op string, status int, body []byte, decoded bool) error {
	if err := rawtree.CheckResponse(status, body); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if !decoded {
		// The body is not printed: some responses contain secrets, such as new API keys.
		return fmt.Errorf("%s: unexpected response from the RawTree API (status %d)", op, status)
	}
	return nil
}

// DatabaseOr returns database, else the provider default. An empty result
// means the API key's own database.
func (c *RawtreeClient) DatabaseOr(database string) string {
	if database != "" {
		return database
	}
	return c.Database
}

// TableURL returns the ingest URL for a table, with the database and extra
// query parameters (for example transform=firehose) set.
func (c *RawtreeClient) TableURL(database, table string, extra url.Values) string {
	q := url.Values{}
	for k, v := range extra {
		q[k] = v
	}
	if database != "" {
		q.Set("database", database)
	}
	u := fmt.Sprintf("%s/v1/tables/%s", c.APIURL, url.PathEscape(table))
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// Data calls a data-plane endpoint (databases, tables, API keys, workflows)
// with the API key.
func (c *RawtreeClient) Data(ctx context.Context, method, path string, query url.Values, body, out any) error {
	return c.do(ctx, method, path, query, body, out)
}

// do sends an untyped request through the SDK, which adds the API key and
// the timeout.
func (c *RawtreeClient) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	u := c.APIURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	sdk := c.SDK.ClientInterface.(*rawtree.BaseClient)
	for _, edit := range sdk.RequestEditors {
		if err := edit(ctx, req); err != nil {
			return err
		}
	}
	resp, err := sdk.Client.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if err := rawtree.CheckResponse(resp.StatusCode, data); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w", method, path, err)
	}
	return nil
}

// JSONBody encodes a request body that a resource builds itself.
// ponytail: the bodies hold only strings, booleans, numbers, slices and maps of them, so Marshal cannot fail.
func JSONBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

// Value returns a pointer to the value of a nullable SDK field, or nil when
// the field is null or missing.
func Value[T any](n nullable.Nullable[T]) *T {
	if v, err := n.Get(); err == nil {
		return &v
	}
	return nil
}

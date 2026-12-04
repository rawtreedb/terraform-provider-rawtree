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
	"regexp"
	"strings"
	"sync"

	"github.com/oapi-codegen/nullable"
	"github.com/rawtreedb/rawtree-sdk-go"
)

// RawtreeClient is the API client shared between provider and resources. It
// is a thin wrapper on the RawTree Go SDK, which sends the requests and
// routes cluster-scoped calls to the regional deployment of the cluster.
//
// RawTree has two credential types:
//   - APIKey (rt_...): bound to one organization, cluster and default database.
//     It can manage databases, tables, API keys and workflows, and it is the
//     credential that AWS ingestion pipelines send data with.
//   - AccessToken (user OAuth or session JWT): required for clusters,
//     connectors, service accounts and federation.
type RawtreeClient struct {
	APIKey       string
	AccessToken  string
	APIURL       string
	Organization string
	Cluster      string
	Database     string
	// Project is only used by rawtree_supabase_cdc_ingestion, which passes it
	// to the supabase-etl worker image unchanged.
	Project string
	// SDK has the generated operations with the API key, for resources that
	// move to typed calls. UserSDK is the same with the access token.
	SDK     *rawtree.Client
	UserSDK *rawtree.Client

	mu     sync.Mutex
	orgIDs map[string]string
}

// Deployment identifies the regional RawTree deployment that serves a cluster.
type Deployment = rawtree.Deployment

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
func New(apiKey, accessToken, apiURL, org, cluster, database, project string) *RawtreeClient {
	apiURL = strings.TrimRight(apiURL, "/")
	// ponytail: rawtree.New fails only on a bad ClientOption, and UserAgent cannot fail.
	sdk, _ := rawtree.New(apiURL, apiKey, UserAgent)
	userSDK, _ := rawtree.New(apiURL, accessToken, UserAgent)
	return &RawtreeClient{
		APIKey:       apiKey,
		AccessToken:  accessToken,
		APIURL:       apiURL,
		Organization: org,
		Cluster:      cluster,
		Database:     database,
		Project:      project,
		SDK:          sdk,
		UserSDK:      userSDK,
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

// Result returns the decoded body of a typed SDK call, or the API error.
// The SDK decodes a body only for the status code that the OpenAPI spec
// declares. For a different 2xx status (for example 201 where the spec says
// 200), Result decodes the body itself.
func Result[T any](op string, status int, body []byte, decoded *T) (*T, error) {
	if err := rawtree.CheckResponse(status, body); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	if decoded != nil {
		return decoded, nil
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		// The body is not printed: some responses contain secrets.
		return nil, fmt.Errorf("%s: unexpected response from the RawTree API (status %d)", op, status)
	}
	return &out, nil
}

// Discard returns the error of an SDK call whose response body is not used,
// such as a delete. It takes the result of the operation without
// "WithResponse", so a body that the SDK cannot decode does not fail the call.
func Discard(op string, resp *http.Response, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if err := rawtree.CheckResponse(resp.StatusCode, body); err != nil {
		return fmt.Errorf("%s: %w", op, err)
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

// Data calls a data-plane endpoint (databases, tables, API keys, workflows).
// It uses the API key when one is configured. Otherwise it uses the access
// token and routes the call to the provider's organization and cluster.
func (c *RawtreeClient) Data(ctx context.Context, method, path string, query url.Values, body, out any) error {
	if c.APIKey != "" {
		return c.do(ctx, c.SDK.ClientWithResponses, nil, method, path, query, body, out)
	}
	return c.InCluster(ctx, c.Cluster, method, path, query, body, out)
}

// User returns the SDK client for organization-level operations on the global
// API (service accounts, federation issuers, regions).
func (c *RawtreeClient) User() (*rawtree.Client, error) {
	return c.UserSDK, c.requireAccessToken()
}

// ClusterClient returns the SDK client of the deployment that hosts a cluster,
// and the request editor that selects the organization and the cluster by ID.
// Pass the editor to each operation. The cluster can be a name or an ID.
func (c *RawtreeClient) ClusterClient(ctx context.Context, cluster string) (*rawtree.ClientWithResponses, rawtree.RequestEditorFn, error) {
	if err := c.requireAccessToken(); err != nil {
		return nil, nil, err
	}
	if c.Organization == "" || cluster == "" {
		return nil, nil, errors.New("this operation needs an organization and a cluster: set the provider 'organization' and 'cluster' attributes (or RAWTREE_ORG and RAWTREE_CLUSTER)")
	}
	orgID, err := c.OrganizationID(ctx)
	if err != nil {
		return nil, nil, err
	}
	route, err := c.UserSDK.FindCluster(ctx, orgID, cluster)
	if err != nil {
		return nil, nil, err
	}
	rc, err := c.UserSDK.Regional(route.Deployment)
	return rc, setHeaders(map[string]string{"X-RawTree-Organization-Id": orgID, "X-RawTree-Cluster-Id": route.ID}), err
}

// DeploymentClient returns the SDK client of a regional deployment, and the
// request editor that selects the organization by ID. A nil deployment is the
// default deployment.
func (c *RawtreeClient) DeploymentClient(ctx context.Context, dep *Deployment) (*rawtree.ClientWithResponses, rawtree.RequestEditorFn, error) {
	orgID, err := c.OrganizationID(ctx)
	if err != nil {
		return nil, nil, err
	}
	var d Deployment
	if dep != nil {
		d = *dep
	}
	rc, err := c.UserSDK.Regional(d)
	return rc, setHeaders(map[string]string{"X-RawTree-Organization-Id": orgID}), err
}

// The organization and cluster name query parameters are deprecated in the
// API, so headers select them.
func setHeaders(headers map[string]string) rawtree.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return nil
	}
}

// Global calls an organization-level endpoint on the global API with the
// access token (organizations, regions, service accounts, federation issuers).
func (c *RawtreeClient) Global(ctx context.Context, method, path string, query url.Values, body, out any) error {
	if err := c.requireAccessToken(); err != nil {
		return err
	}
	return c.do(ctx, c.UserSDK.ClientWithResponses, nil, method, path, query, body, out)
}

// InCluster calls a cluster-scoped endpoint with the access token. It selects
// the organization and cluster by ID and routes the call to the deployment
// that hosts the cluster. The cluster can be a name or an ID.
func (c *RawtreeClient) InCluster(ctx context.Context, cluster, method, path string, query url.Values, body, out any) error {
	if err := c.requireAccessToken(); err != nil {
		return err
	}
	if c.Organization == "" || cluster == "" {
		return errors.New("this operation needs an organization and a cluster: set the provider 'organization' and 'cluster' attributes (or RAWTREE_ORG and RAWTREE_CLUSTER)")
	}
	orgID, err := c.OrganizationID(ctx)
	if err != nil {
		return err
	}
	route, err := c.UserSDK.FindCluster(ctx, orgID, cluster)
	if err != nil {
		return err
	}
	headers := map[string]string{"X-RawTree-Organization-Id": orgID, "X-RawTree-Cluster-Id": route.ID}
	return c.regional(ctx, route.Deployment, headers, method, path, query, body, out)
}

// Deployed calls an organization-scoped endpoint on a regional deployment
// with the access token. A nil deployment is the default deployment.
func (c *RawtreeClient) Deployed(ctx context.Context, dep *Deployment, method, path string, query url.Values, body, out any) error {
	if err := c.requireAccessToken(); err != nil {
		return err
	}
	orgID, err := c.OrganizationID(ctx)
	if err != nil {
		return err
	}
	var d Deployment
	if dep != nil {
		d = *dep
	}
	return c.regional(ctx, d, map[string]string{"X-RawTree-Organization-Id": orgID}, method, path, query, body, out)
}

// regional sends a request to one deployment. The organization and cluster
// name query parameters are deprecated in the API, so the headers select them.
func (c *RawtreeClient) regional(ctx context.Context, d Deployment, headers map[string]string, method, path string, query url.Values, body, out any) error {
	rc, err := c.UserSDK.Regional(d)
	if err != nil {
		return err
	}
	return c.do(ctx, rc, headers, method, path, query, body, out)
}

// OrganizationID resolves the provider organization name to its ID.
// ponytail: cached for the provider run, the ID of an organization does not change.
func (c *RawtreeClient) OrganizationID(ctx context.Context) (string, error) {
	if c.Organization == "" {
		return "", errors.New("this operation needs an organization: set the provider 'organization' attribute or RAWTREE_ORG")
	}
	if err := c.requireAccessToken(); err != nil {
		return "", err
	}
	c.mu.Lock()
	id, ok := c.orgIDs[c.Organization]
	c.mu.Unlock()
	if ok {
		return id, nil
	}
	id, err := c.UserSDK.OrganizationID(ctx, c.Organization)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	if c.orgIDs == nil {
		c.orgIDs = map[string]string{}
	}
	c.orgIDs[c.Organization] = id
	c.mu.Unlock()
	return id, nil
}

// Region is an organization region from GET /v1/regions.
type Region struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	CloudRegion  string  `json:"cloud_region"`
	DeploymentID *string `json:"deployment_id"`
	Enabled      bool    `json:"enabled"`
}

// Deployment returns the routing target of the region, or nil.
func (r Region) Deployment() *Deployment {
	if r.DeploymentID == nil || !validRouting(*r.DeploymentID, r.CloudRegion) {
		return nil
	}
	return &Deployment{ID: *r.DeploymentID, Region: r.CloudRegion}
}

// Regions lists the regions of the provider organization.
func (c *RawtreeClient) Regions(ctx context.Context) ([]Region, error) {
	orgID, err := c.OrganizationID(ctx)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Regions []Region `json:"regions"`
	}
	if err := c.Global(ctx, http.MethodGet, "/v1/regions", url.Values{"organization_id": {orgID}}, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Regions, nil
}

// ClusterDeployment finds the deployment that hosts a cluster (name or ID) of
// the provider organization. Nil means the default deployment.
func (c *RawtreeClient) ClusterDeployment(ctx context.Context, cluster string) (*Deployment, error) {
	orgID, err := c.OrganizationID(ctx)
	if err != nil {
		return nil, err
	}
	route, err := c.UserSDK.FindCluster(ctx, orgID, cluster)
	if err != nil || route.Deployment == (Deployment{}) {
		return nil, err
	}
	return &route.Deployment, nil
}

// ForgetCluster drops a cached route, for example after a cluster is deleted.
func (c *RawtreeClient) ForgetCluster(id, name string) {
	c.mu.Lock()
	orgID := c.orgIDs[c.Organization]
	c.mu.Unlock()
	c.UserSDK.ForgetCluster(orgID, id, name)
}

func (c *RawtreeClient) requireAccessToken() error {
	if c.AccessToken == "" {
		return errors.New("this operation needs a RawTree user access token (OAuth or session JWT): set the provider 'access_token' attribute or RAWTREE_ACCESS_TOKEN. API keys (rt_...) cannot manage clusters, connectors, service accounts or federation")
	}
	return nil
}

var hexID = regexp.MustCompile(`^([0-9a-f]{8}|[0-9a-f]{32})$`)
var cloudRegion = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)+-[1-9][0-9]*$`)

// validRouting matches the rtree CLI check on deployment IDs and regions.
func validRouting(deployment, region string) bool {
	return hexID.MatchString(deployment) && len(region) <= 63 && cloudRegion.MatchString(region)
}

// do sends an untyped request through a client of the SDK, which adds the
// credential, the routing headers and the timeout.
func (c *RawtreeClient) do(ctx context.Context, cw *rawtree.ClientWithResponses, headers map[string]string, method, path string, query url.Values, body, out any) error {
	sdk := cw.ClientInterface.(*rawtree.BaseClient)
	u := strings.TrimRight(sdk.Server, "/") + path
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
	for k, v := range headers {
		req.Header.Set(k, v)
	}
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

// Null returns the nullable SDK field for an optional value: null when v is nil.
func Null[T any](v *T) nullable.Nullable[T] {
	if v == nil {
		return nullable.NewNullNullable[T]()
	}
	return nullable.NewNullableWithValue(*v)
}

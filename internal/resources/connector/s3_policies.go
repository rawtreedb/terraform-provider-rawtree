package connector

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rawtreedb/rawtree-sdk-go"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

// S3PoliciesDataSource renders the IAM documents for the role of an S3
// connector. The API needs only the bucket URI, so the role can exist before
// the connector.
type S3PoliciesDataSource struct {
	client *client.RawtreeClient
}

type s3PoliciesModel struct {
	Cluster          types.String `tfsdk:"cluster"`
	BucketURI        types.String `tfsdk:"bucket_uri"`
	AccessPolicy     types.String `tfsdk:"access_policy"`
	TrustPolicy      types.String `tfsdk:"trust_policy"`
	ClusterRoleARN   types.String `tfsdk:"cluster_role_arn"`
	BackendRoleARN   types.String `tfsdk:"backend_role_arn"`
	ExternalID       types.String `tfsdk:"external_id"`
	RequiredRoleTags types.Map    `tfsdk:"required_role_tags"`
}

func NewS3PoliciesDataSource() datasource.DataSource {
	return &S3PoliciesDataSource{}
}

func (d *S3PoliciesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_connector_aws_policies"
}

func (d *S3PoliciesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "IAM documents for the role that a rawtree_s3_connector assumes: the access policy, the trust policy and the tags that the role must have. Interactive use only: requires a user access token.",
		Attributes: map[string]schema.Attribute{
			"cluster":          schema.StringAttribute{Description: "Cluster name or ID. Defaults to the provider cluster.", Optional: true, Computed: true},
			"bucket_uri":       schema.StringAttribute{Description: "s3://bucket/key-pattern, the same value as in the connector.", Required: true},
			"access_policy":    schema.StringAttribute{Description: "JSON policy to attach to the role: read access to the bucket and management of its notifications.", Computed: true},
			"trust_policy":     schema.StringAttribute{Description: "JSON trust policy of the role.", Computed: true},
			"cluster_role_arn": schema.StringAttribute{Description: "IAM role of the cluster. Its RawTree server assumes the role to read files.", Computed: true},
			"backend_role_arn": schema.StringAttribute{Description: "IAM role of the RawTree backend. It assumes the role to manage the bucket notifications.", Computed: true},
			"external_id":      schema.StringAttribute{Description: "External ID of the organization. It is the same for all S3 connectors of the organization.", Computed: true},
			"required_role_tags": schema.MapAttribute{
				Description: "Tags that the role must have, all of them, or RawTree cannot assume the role.",
				ElementType: types.StringType,
				Computed:    true,
			},
		},
	}
}

func (d *S3PoliciesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.RawtreeClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.RawtreeClient, got: %T", req.ProviderData))
		return
	}
	d.client = c
}

func (d *S3PoliciesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m s3PoliciesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.Cluster.IsNull() {
		m.Cluster = types.StringValue(d.client.Cluster)
	}

	var p *rawtree.S3ConnectorAwsPolicies
	sdk, route, err := d.client.ClusterClient(ctx, m.Cluster.ValueString())
	if err == nil {
		var pr *rawtree.ConnectorsAwsIamPoliciesRenderResp
		body := rawtree.S3ConnectorAwsPoliciesRequest{BucketUri: m.BucketURI.ValueString()}
		if pr, err = sdk.ConnectorsAwsIamPoliciesRenderWithResponse(ctx, nil, body, route); err == nil {
			p, err = client.Result("render S3 connector policies", pr.StatusCode(), pr.Body, pr.JSON200)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading S3 connector policies", err.Error())
		return
	}

	// ponytail: the policies are JSON objects from the API, so Marshal cannot fail.
	access, _ := json.Marshal(p.AccessPolicy)
	trust, _ := json.Marshal(p.RoleTrust.TrustPolicy)
	m.AccessPolicy = types.StringValue(string(access))
	m.TrustPolicy = types.StringValue(string(trust))
	m.ClusterRoleARN = types.StringValue(p.RoleTrust.ClusterRoleArn)
	m.BackendRoleARN = types.StringValue(p.RoleTrust.BackendRoleArn)
	m.ExternalID = types.StringValue(p.RoleTrust.ExternalId)
	tags := map[string]string{}
	for _, t := range p.RequiredRoleTags {
		tags[t.Key] = t.Value
	}
	tagMap, diags := types.MapValueFrom(ctx, types.StringType, tags)
	resp.Diagnostics.Append(diags...)
	m.RequiredRoleTags = tagMap
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

package connector

import (
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rawtreedb/rawtree-sdk-go"
)

type S3Model struct {
	Base
	BucketURI    types.String    `tfsdk:"bucket_uri"`
	RoleARN      types.String    `tfsdk:"role_arn"`
	Format       types.String    `tfsdk:"format"`
	FromTime     types.String    `tfsdk:"from_time"`
	Destinations []S3Destination `tfsdk:"destinations"`
}

type S3Destination struct {
	Target
}

func NewS3Resource() resource.Resource {
	return &Resource[S3Model, *S3Model]{typ: "s3", schema: s3Schema}
}

func s3Schema() schema.Schema {
	s := connectorSchema("new files in an Amazon S3 bucket", map[string]schema.Attribute{
		"bucket_uri": schema.StringAttribute{
			Description: "s3://bucket/key-pattern. In the pattern, * and ? match in one path segment, ** matches across segments, and **/ matches zero or more directories. The bucket must be in the AWS region of the cluster deployment.",
			Required:    true,
		},
		"role_arn": schema.StringAttribute{
			Description: "ARN of the IAM role that RawTree assumes to read the bucket. The data source rawtree_s3_connector_aws_policies gives the policies and the tags that the role needs.",
			Required:    true,
		},
		"format": schema.StringAttribute{
			Description:   "File format: ndjson, csv or parquet. When not set, the API uses the extension of the key pattern (.ndjson, .jsonl, .csv or .parquet).",
			Optional:      true,
			Computed:      true,
			Validators:    []validator.String{stringvalidator.OneOf("ndjson", "csv", "parquet")},
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"from_time": schema.StringAttribute{
			Description: "RFC 3339 time. The connector ignores the objects that changed before this time.",
			Optional:    true,
		},
	}, nil)
	// S3 connectors have no batch settings and no credentials.
	delete(s.Attributes, "batch")
	s.Attributes["credentials_wo_version"] = schema.Int64Attribute{Description: "Not used: S3 connectors have no credentials.", Optional: true}
	dests := s.Attributes["destinations"].(schema.ListNestedAttribute)
	dests.Description = "The table that the connector writes to. An S3 connector has exactly one destination."
	dests.Validators = []validator.List{listvalidator.SizeBetween(1, 1)}
	s.Attributes["destinations"] = dests
	return s
}

func (m *S3Model) destinations() []DestinationModel {
	out := make([]DestinationModel, len(m.Destinations))
	for i, d := range m.Destinations {
		out[i] = DestinationModel{Target: d.Target}
	}
	return out
}

func (m *S3Model) setDestinations(dests []DestinationModel) {
	m.Destinations = make([]S3Destination, len(dests))
	for i, d := range dests {
		m.Destinations[i] = S3Destination{Target: d.Target}
	}
}

func (m *S3Model) settings() map[string]any {
	s := map[string]any{}
	put(s, "bucket_uri", m.BucketURI)
	put(s, "format", m.Format)
	put(s, "from_time", m.FromTime)
	auth := map[string]any{"type": "iam_role"}
	put(auth, "role_arn", m.RoleARN)
	s["auth"] = auth
	return s
}

func (m *S3Model) secrets(map[string]any) {}

func (m *S3Model) read(r remote, _ *rawtree.ConnectorItem) {
	m.BucketURI = r.str(m.BucketURI, "bucket_uri")
	// The API fills the format, so read it also when the configuration does not set it.
	m.Format = remote{r.m, true}.str(m.Format, "format")
	m.FromTime = sameTime(m.FromTime, r.str(m.FromTime, "from_time"))
	if a, ok := r.sub("auth", true); ok {
		m.RoleARN = a.str(m.RoleARN, "role_arn")
	}
}

// sameTime keeps the configured spelling of a time that the API returns in another form.
func sameTime(configured, api types.String) types.String {
	c, err1 := time.Parse(time.RFC3339, configured.ValueString())
	a, err2 := time.Parse(time.RFC3339, api.ValueString())
	if err1 == nil && err2 == nil && c.Equal(a) {
		return configured
	}
	return api
}

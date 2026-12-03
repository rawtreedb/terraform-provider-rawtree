package s3_ingestion

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
	"github.com/rawtreedb/terraform-provider-rawtree/internal/util"
)

// planFor runs ModifyPlan for a resource that was applied with the old URL
// and key, against a provider with the new ones.
func planFor(t *testing.T, r *S3IngestionResource, database types.String) S3IngestionModel {
	t.Helper()
	ctx := context.Background()
	s := resourceSchema()
	null := tftypes.NewValue(s.Type().TerraformType(ctx), nil)
	m := S3IngestionModel{
		ID: types.StringValue("id"), Table: types.StringValue("events"), Bucket: types.StringValue("b"),
		Prefix: types.StringValue(""), FilePattern: types.StringValue(""), Format: types.StringValue("json"),
		Region: types.StringValue("us-east-1"), APIURL: types.StringValue("https://old.example.com"),
		APIKeyHash: types.StringValue(util.HashString("old")), Database: types.StringValue("analytics"),
		GlueJobName: types.StringValue("j"), GlueJobRunID: types.StringValue("r"),
		LambdaFunctionARN: types.StringValue("l"), EventBridgeRuleARN: types.StringValue("e"),
	}
	state := tfsdk.State{Schema: s, Raw: null}
	if d := state.Set(ctx, &m); d.HasError() {
		t.Fatal(d.Errors())
	}
	m.Database = database
	config := tfsdk.Plan{Schema: s, Raw: null}
	if d := config.Set(ctx, &m); d.HasError() {
		t.Fatal(d.Errors())
	}
	req := resource.ModifyPlanRequest{
		State:  state,
		Plan:   tfsdk.Plan{Schema: s, Raw: state.Raw},
		Config: tfsdk.Config{Schema: s, Raw: config.Raw},
	}
	resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: state.Raw}}
	r.ModifyPlan(ctx, req, resp)
	var out S3IngestionModel
	if d := resp.Plan.Get(ctx, &out); d.HasError() || resp.Diagnostics.HasError() {
		t.Fatal(d.Errors(), resp.Diagnostics.Errors())
	}
	return out
}

// Read keeps the last-applied api_url and api_key_hash in state, so a change
// of only the key or only the URL must show in the plan and start an Update.
func TestModifyPlanDetectsCredentialChange(t *testing.T) {
	db := types.StringValue("analytics")
	keyOnly := planFor(t, &S3IngestionResource{client: client.New("new", "", "https://old.example.com", "", "", "", "")}, db)
	if keyOnly.APIKeyHash.ValueString() != util.HashString("new") || keyOnly.APIURL.ValueString() != "https://old.example.com" {
		t.Errorf("key-only change: %v %v", keyOnly.APIKeyHash, keyOnly.APIURL)
	}
	urlOnly := planFor(t, &S3IngestionResource{client: client.New("old", "", "https://new.example.com", "", "", "", "")}, db)
	if urlOnly.APIURL.ValueString() != "https://new.example.com" || urlOnly.APIKeyHash.ValueString() != util.HashString("old") {
		t.Errorf("url-only change: %v %v", urlOnly.APIURL, urlOnly.APIKeyHash)
	}
}

// A database that another resource sets in the same apply is unknown at plan
// time. The plan must not replace it with the provider default.
func TestModifyPlanKeepsUnknownDatabase(t *testing.T) {
	r := &S3IngestionResource{client: client.New("old", "", "https://old.example.com", "", "", "fallback", "")}
	if got := planFor(t, r, types.StringUnknown()).Database; !got.IsUnknown() {
		t.Errorf("database = %v, want unknown", got)
	}
}

// An update must send the new database and endpoint to the Glue job, and keep
// the script location and the role, because UpdateJob replaces the definition.
func TestGlueJobDefinition(t *testing.T) {
	r := &S3IngestionResource{client: client.New("k", "", "https://api.rawtree.com", "", "", "", "")}
	plan := S3IngestionModel{Table: types.StringValue("events"), Bucket: types.StringValue("b"), Format: types.StringValue("json")}
	def := glueJobDefinition("arn:role", "b", "script.py", r.glueParams(plan, "analytics"))
	args := def.DefaultArguments
	if args["--DATABASE"] != "analytics" || args["--INGEST_ENDPOINT"] != "https://api.rawtree.com/v1/tables/events" || args["--API_KEY"] != "k" {
		t.Errorf("arguments: %v", args)
	}
	if *def.Role != "arn:role" || *def.Command.ScriptLocation != "s3://b/script.py" || *def.Timeout != 480 {
		t.Errorf("definition: %+v %+v", def, def.Command)
	}
}

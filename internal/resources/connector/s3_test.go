package connector

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

const (
	s3Item = `"type": "s3",
  "destinations": [{"id": "dest-1", "database": "default", "table": "logs"}],
  "settings": {"bucket_uri": "s3://logs/app/**/*.ndjson", "format": "ndjson",
    "auth": {"type": "iam_role", "role_arn": "arn:aws:iam::123456789012:role/rawtree"}, "from_time": "2026-01-01T00:00:00Z"}`
	s3Policies = `{"access_policy": {"Version": "2012-10-17", "Statement": []},
  "role_trust": {"cluster_role_arn": "arn:aws:iam::1:role/cluster", "backend_role_arn": "arn:aws:iam::1:role/backend",
    "external_id": "ext-1", "trust_policy": {"Version": "2012-10-17"}},
  "required_role_tags": [{"key": "rawtree.com/cluster", "value": "c-1"}]}`
)

func s3Plan() S3Model {
	return S3Model{
		Base:         unknownBase("orders"),
		BucketURI:    types.StringValue("s3://logs/app/**/*.ndjson"),
		RoleARN:      types.StringValue("arn:aws:iam::123456789012:role/rawtree"),
		Format:       types.StringUnknown(),
		FromTime:     types.StringValue("2026-01-01T01:00:00+01:00"),
		Destinations: []S3Destination{{Target: target("", "default", "logs")}},
	}
}

func TestS3CreateSendsRoleAndReadsFormat(t *testing.T) {
	calls, url := newFakeAPI(t, s3Item, http.StatusOK)
	h := newHarness[S3Model](t, NewS3Resource(), url)
	m := h.create(s3Plan(), s3Plan())

	body := (*calls)[0].body
	settings := body["settings"].(map[string]any)
	auth := settings["auth"].(map[string]any)
	if body["type"] != "s3" || auth["type"] != "iam_role" || auth["role_arn"] != "arn:aws:iam::123456789012:role/rawtree" ||
		settings["bucket_uri"] != "s3://logs/app/**/*.ndjson" || settings["from_time"] != "2026-01-01T01:00:00+01:00" {
		t.Errorf("unexpected request %v", body)
	}
	if _, ok := settings["format"]; ok {
		t.Errorf("format is not configured, so the request must not have it: %v", settings)
	}
	if dest := body["destinations"].([]any)[0].(map[string]any); len(dest) != 2 {
		t.Errorf("an S3 destination has only database and table: %v", dest)
	}
	// The API infers the format, and returns the same time in UTC.
	if m.Format.ValueString() != "ndjson" || m.FromTime.ValueString() != "2026-01-01T01:00:00+01:00" || m.Destinations[0].ID.ValueString() != "dest-1" {
		t.Errorf("unexpected state %+v", m)
	}

	resp := h.read(h.imported())
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	if got := h.model(resp.State); got.RoleARN.ValueString() != "arn:aws:iam::123456789012:role/rawtree" || got.BucketURI.IsNull() ||
		got.FromTime.ValueString() != "2026-01-01T00:00:00Z" {
		t.Errorf("an import must read all values: %+v", got)
	}
}

func TestS3Schema(t *testing.T) {
	s := s3Schema()
	if d := s.ValidateImplementation(context.Background()); d.HasError() {
		t.Fatal(d)
	}
	if _, ok := s.Attributes["batch"]; ok {
		t.Error("S3 connectors have no batch settings")
	}
	if !s.Attributes["format"].IsComputed() {
		t.Error("format must be computed: the API infers it")
	}
}

func TestS3PoliciesDataSource(t *testing.T) {
	ctx := context.Background()
	calls, url := newFakeAPI(t, s3Item, http.StatusOK)
	d := &S3PoliciesDataSource{client: client.New("", "jwt", url, "acme", "main", "", "")}
	var sr datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &sr)
	typ := sr.Schema.Type().TerraformType(ctx)
	config := tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(typ, nil)}
	config.Set(ctx, &s3PoliciesModel{BucketURI: types.StringValue("s3://logs/app/*.csv"), RequiredRoleTags: types.MapNull(types.StringType)})
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sr.Schema, Raw: tftypes.NewValue(typ, nil)}}
	d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(config)}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}

	if len(*calls) != 1 || (*calls)[0].body["bucket_uri"] != "s3://logs/app/*.csv" || (*calls)[0].query != "0b0e6a1c-6f0b-4c53-9d5e-3f0e3f6f7a11/c-1?" {
		t.Fatalf("unexpected calls %+v", *calls)
	}
	var m s3PoliciesModel
	resp.State.Get(ctx, &m)
	tags := m.RequiredRoleTags.Elements()
	if m.Cluster.ValueString() != "main" || m.ExternalID.ValueString() != "ext-1" || m.TrustPolicy.ValueString() != `{"Version":"2012-10-17"}` ||
		m.AccessPolicy.ValueString() != `{"Statement":[],"Version":"2012-10-17"}` || tags["rawtree.com/cluster"].(types.String).ValueString() != "c-1" {
		t.Errorf("unexpected state %+v", m)
	}
}

func TestS3ModifyPlanAllowsRenameRefusesBucket(t *testing.T) {
	ctx := context.Background()
	calls, url := newFakeAPI(t, s3Item, http.StatusOK)
	h := newHarness[S3Model](t, NewS3Resource(), url)
	saved := h.create(s3Plan(), s3Plan())
	*calls = nil
	run := func(change func(*S3Model)) fwresource.ModifyPlanResponse {
		plan := saved
		plan.Destinations = []S3Destination{{Target: target("", "default", "logs")}}
		plan.Revision, plan.UpdatedAt = types.Int64Unknown(), types.StringUnknown()
		change(&plan)
		resp := fwresource.ModifyPlanResponse{Plan: tfsdk.Plan(h.state(plan))}
		h.r.ModifyPlan(ctx, fwresource.ModifyPlanRequest{Plan: resp.Plan, State: h.state(saved)}, &resp)
		return resp
	}
	if d := run(func(m *S3Model) { m.Name = types.StringValue("renamed") }).Diagnostics; d.HasError() {
		t.Errorf("a rename must plan: %v", d)
	}
	if !run(func(m *S3Model) { m.BucketURI = types.StringValue("s3://other/*.csv") }).Diagnostics.HasError() {
		t.Error("a change of the bucket must fail the plan")
	}
}

func TestCreateRetriesIAMPropagation(t *testing.T) {
	calls, url := newFakeAPI(t, s3Item, http.StatusOK)
	h := newHarness[S3Model](t, NewS3Resource(), url)
	iamRetry, failCreates = 0, 2
	t.Cleanup(func() { iamRetry, failCreates = 5*time.Second, 0 })
	if m := h.create(s3Plan(), s3Plan()); m.ID.ValueString() != "conn-1" || len(*calls) != 3 {
		t.Errorf("expected 3 creates, got %d calls", len(*calls))
	}

	// After iamWait, the error goes to the user.
	iamWait, failCreates = 0, 1
	t.Cleanup(func() { iamWait = 2 * time.Minute })
	resp := fwresource.CreateResponse{State: h.empty()}
	h.r.Create(context.Background(), fwresource.CreateRequest{Plan: tfsdk.Plan(h.state(s3Plan())), Config: tfsdk.Config(h.state(s3Plan()))}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Error("expected the IAM error after the wait")
	}
}

func TestDeleteWaitsForS3Retirement(t *testing.T) {
	calls, url := newFakeAPI(t, s3Item, http.StatusOK)
	h := newHarness[S3Model](t, NewS3Resource(), url)
	saved := h.create(s3Plan(), s3Plan())
	*calls = nil
	iamRetry, pendingDeletes = 0, 2
	t.Cleanup(func() { iamRetry, pendingDeletes = 5*time.Second, 0 })
	resp := fwresource.DeleteResponse{State: h.state(saved)}
	h.r.Delete(context.Background(), fwresource.DeleteRequest{State: h.state(saved)}, &resp)
	if resp.Diagnostics.HasError() || len(*calls) != 3 {
		t.Errorf("expected 3 deletes and no error, got %d calls, %v", len(*calls), resp.Diagnostics)
	}
}

func TestDeleteFailsWhenStillDeleting(t *testing.T) {
	calls, url := newFakeAPI(t, s3Item, http.StatusOK)
	h := newHarness[S3Model](t, NewS3Resource(), url)
	saved := h.create(s3Plan(), s3Plan())
	*calls = nil
	iamRetry, deleteWait, pendingDeletes = 0, 0, 1
	t.Cleanup(func() { iamRetry, deleteWait, pendingDeletes = 5*time.Second, 10*time.Minute, 0 })
	resp := fwresource.DeleteResponse{State: h.state(saved)}
	h.r.Delete(context.Background(), fwresource.DeleteRequest{State: h.state(saved)}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Error("expected an error when the connector is still deleting after the wait")
	}
}

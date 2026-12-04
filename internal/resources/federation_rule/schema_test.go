package federation_rule

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestResourceSchema(t *testing.T) {
	t.Parallel()

	s := resourceSchema()
	if diags := s.ValidateImplementation(context.Background()); diags.HasError() {
		t.Fatalf("schema: %v", diags)
	}
	for _, attr := range []string{"name", "issuer_id", "allowed_audiences", "claim_conditions", "principal_type", "principal_id", "database"} {
		if !s.Attributes[attr].IsRequired() {
			t.Errorf("%s should be required", attr)
		}
	}
	for _, attr := range []string{"cluster", "description", "permission", "database_roles", "enabled"} {
		if !s.Attributes[attr].IsOptional() {
			t.Errorf("%s should be optional", attr)
		}
	}
	for _, attr := range []string{"id", "cluster", "organization_id", "cluster_id", "enabled", "created_at", "updated_at"} {
		if !s.Attributes[attr].IsComputed() {
			t.Errorf("%s should be computed", attr)
		}
	}
}

// The API deletes a rule with its principal, so a principal change must
// replace the rule and not update it.
func TestPrincipalChangeReplacesRule(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"principal_type", "principal_id"} {
		attr := resourceSchema().Attributes[name].(schema.StringAttribute)
		req := planmodifier.StringRequest{StateValue: types.StringValue("old"), PlanValue: types.StringUnknown(), ConfigValue: types.StringUnknown(),
			State: tfsdk.State{Raw: tftypes.NewValue(tftypes.String, "x")}, Plan: tfsdk.Plan{Raw: tftypes.NewValue(tftypes.String, "x")}}
		resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
		for _, m := range attr.PlanModifiers {
			m.PlanModifyString(context.Background(), req, resp)
		}
		if !resp.RequiresReplace {
			t.Errorf("a change of %s should replace the rule", name)
		}
	}
}

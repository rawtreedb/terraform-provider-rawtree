package workflow

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestList(t *testing.T) {
	ctx := context.Background()
	r, _ := newTest(t, fakeResponse{http.StatusOK, `{"workflows":[` + createdItem + `,` + createdItem + `]}`})
	var identity resource.IdentitySchemaResponse
	r.IdentitySchema(ctx, resource.IdentitySchemaRequest{}, &identity)

	var stream list.ListResultsStream
	r.List(ctx, list.ListRequest{Limit: 1, IncludeResource: true, ResourceSchema: resourceSchema(), ResourceIdentitySchema: identity.IdentitySchema}, &stream)
	count := 0
	for result := range stream.Results {
		if result.Diagnostics.HasError() {
			t.Fatal(result.Diagnostics)
		}
		count++
		var id types.String
		var state workflowModel
		if diags := result.Identity.GetAttribute(ctx, path.Root("id"), &id); diags.HasError() {
			t.Fatal(diags)
		}
		if diags := result.Resource.Get(ctx, &state); diags.HasError() {
			t.Fatal(diags)
		}
		if id.ValueString() == "" || !id.Equal(state.ID) || state.Name.ValueString() != result.DisplayName || state.SQL.ValueString() == "" {
			t.Errorf("identity %s, state %+v, display name %q", id, state, result.DisplayName)
		}
	}
	if count != 1 {
		t.Errorf("got %d results, want 1 (the limit)", count)
	}
}

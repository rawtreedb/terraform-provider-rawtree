package database

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestList(t *testing.T) {
	ctx := context.Background()
	r, api, s := setup(t)
	for _, name := range []string{"analytics", "default", "events", "system", "zeta"} {
		api.databases = append(api.databases, map[string]any{"name": name, "s3_storage": nil})
	}
	var identity resource.IdentitySchemaResponse
	r.IdentitySchema(ctx, resource.IdentitySchemaRequest{}, &identity)

	for _, tc := range []struct {
		limit int64
		want  []string
	}{
		{100, []string{"analytics", "events", "zeta"}},
		// The limit counts results, not the built-in databases that are skipped.
		{2, []string{"analytics", "events"}},
	} {
		var stream list.ListResultsStream
		r.List(ctx, list.ListRequest{Limit: tc.limit, IncludeResource: true, ResourceSchema: s, ResourceIdentitySchema: identity.IdentitySchema}, &stream)
		var got []string
		for result := range stream.Results {
			if result.Diagnostics.HasError() {
				t.Fatal(result.Diagnostics)
			}
			var id types.String
			var state DatabaseModel
			if diags := result.Identity.GetAttribute(ctx, path.Root("id"), &id); diags.HasError() {
				t.Fatal(diags)
			}
			if diags := result.Resource.Get(ctx, &state); diags.HasError() {
				t.Fatal(diags)
			}
			if id.ValueString() != result.DisplayName || state.Name.ValueString() != result.DisplayName {
				t.Errorf("identity %s, name %s, display name %s", id, state.Name, result.DisplayName)
			}
			got = append(got, result.DisplayName)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("limit %d: got %v, want %v", tc.limit, got, tc.want)
		}
	}
}

package database

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	listschema "github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
	"github.com/rawtreedb/terraform-provider-rawtree/internal/util"
)

var (
	_ resource.ResourceWithIdentity  = &DatabaseResource{}
	_ list.ListResourceWithConfigure = &DatabaseResource{}
)

func NewListResource() list.ListResource {
	return &DatabaseResource{}
}

func (r *DatabaseResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = util.IDIdentitySchema("Database name.")
}

func (r *DatabaseResource) ListResourceConfigSchema(_ context.Context, _ list.ListResourceSchemaRequest, resp *list.ListResourceSchemaResponse) {
	resp.Schema = listschema.Schema{
		Description: "Lists the databases of the cluster that the provider credentials select.",
	}
}

func (r *DatabaseResource) List(ctx context.Context, req list.ListRequest, stream *list.ListResultsStream) {
	lr, err := r.client.SDK.DatabasesListWithResponse(ctx, nil)
	if err == nil {
		err = client.Check("list databases", lr.StatusCode(), lr.Body, lr.JSON200 != nil)
	}
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("Error listing databases", err.Error())
		stream.Results = list.ListResultsStreamDiagnostics(diags)
		return
	}
	stream.Results = func(yield func(list.ListResult) bool) {
		var count int64
		for i := range lr.JSON200.Databases {
			item := &lr.JSON200.Databases[i]
			// The API refuses to delete these two, so Terraform cannot manage them.
			if item.Name == "default" || item.Name == "system" {
				continue
			}
			if count >= req.Limit {
				return
			}
			count++
			var state DatabaseModel
			applyItem(&state, item)
			result := req.NewListResult(ctx)
			result.DisplayName = item.Name
			result.Diagnostics.Append(util.SetIdentityID(ctx, result.Identity, state.ID)...)
			if req.IncludeResource {
				result.Diagnostics.Append(result.Resource.Set(ctx, &state)...)
			}
			if !yield(result) {
				return
			}
		}
	}
}

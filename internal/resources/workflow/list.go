package workflow

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/list"
	listschema "github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/util"
)

var (
	_ resource.ResourceWithIdentity  = &WorkflowResource{}
	_ list.ListResourceWithConfigure = &WorkflowResource{}
)

func NewListResource() list.ListResource {
	return &WorkflowResource{}
}

func (r *WorkflowResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = util.IDIdentitySchema("Workflow ID.")
}

func (r *WorkflowResource) ListResourceConfigSchema(_ context.Context, _ list.ListResourceSchemaRequest, resp *list.ListResourceSchemaResponse) {
	resp.Schema = listschema.Schema{
		Description: "Lists the workflows of the cluster that the provider credentials select.",
	}
}

func (r *WorkflowResource) List(ctx context.Context, req list.ListRequest, stream *list.ListResultsStream) {
	var body struct {
		Workflows []apiWorkflow `json:"workflows"`
	}
	lr, err := r.client.SDK.WorkflowsListWithResponse(ctx, nil)
	if err == nil {
		err = decodeResponse("list workflows", lr.StatusCode(), lr.Body, &body)
	}
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("Failed to list workflows", err.Error())
		stream.Results = list.ListResultsStreamDiagnostics(diags)
		return
	}
	stream.Results = func(yield func(list.ListResult) bool) {
		for i, w := range body.Workflows {
			if int64(i) >= req.Limit {
				return
			}
			// The same state as after an import: no prior values.
			state := toModel(w, workflowModel{}, nil, false)
			result := req.NewListResult(ctx)
			result.DisplayName = w.Name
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

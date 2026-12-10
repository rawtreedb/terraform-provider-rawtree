package util

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// IDIdentitySchema is the resource identity of a resource that one "id" string identifies.
func IDIdentitySchema(description string) identityschema.Schema {
	return identityschema.Schema{Attributes: map[string]identityschema.Attribute{
		"id": identityschema.StringAttribute{RequiredForImport: true, Description: description},
	}}
}

// SetIdentityID sets the identity "id". It is a no-op for a Terraform version
// that has no resource identity.
func SetIdentityID(ctx context.Context, identity *tfsdk.ResourceIdentity, id types.String) diag.Diagnostics {
	if identity == nil {
		return nil
	}
	return identity.SetAttribute(ctx, path.Root("id"), id)
}

// ImportID returns the import ID. An import block with an identity, as
// terraform query generates, has no ID: the "id" of the identity is used.
func ImportID(ctx context.Context, req resource.ImportStateRequest) (types.String, diag.Diagnostics) {
	if req.ID != "" || req.Identity == nil {
		return types.StringValue(req.ID), nil
	}
	var id types.String
	diags := req.Identity.GetAttribute(ctx, path.Root("id"), &id)
	return id, diags
}

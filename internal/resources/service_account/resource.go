package service_account

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rawtreedb/rawtree-sdk-go"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

var (
	_ resource.Resource                = &ServiceAccountResource{}
	_ resource.ResourceWithConfigure   = &ServiceAccountResource{}
	_ resource.ResourceWithImportState = &ServiceAccountResource{}
)

var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type ServiceAccountResource struct {
	client *client.RawtreeClient
}

type ServiceAccountModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	Name           types.String `tfsdk:"name"`
	Description    types.String `tfsdk:"description"`
	Role           types.String `tfsdk:"role"`
}

func NewResource() resource.Resource {
	return &ServiceAccountResource{}
}

func (r *ServiceAccountResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_account"
}

func resourceSchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		Description: "Manages a Tinybird RawTree service account in the provider organization. Changing the name or description replaces the account. Role changes and deletion require a first-party admin session.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Service account ID. Use it as principal_id in a rawtree_federation_rule.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"organization_id": schema.StringAttribute{
				Description:   "ID of the organization that owns the service account.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				Description:   "Name, unique within the organization: lowercase letters and digits separated by single hyphens, 1-128 characters.",
				Required:      true,
				PlanModifiers: replace,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 128),
					stringvalidator.RegexMatches(namePattern, "must be lowercase letters and digits separated by single hyphens"),
				},
			},
			"description": schema.StringAttribute{
				Description:   "Description, at most 2000 UTF-8 bytes.",
				Optional:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{stringvalidator.LengthAtMost(2000)},
			},
			"role": schema.StringAttribute{
				Description: "Organization role, either member (default) or admin. Updates preserve the account ID, API keys and federation rules.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("member"),
				Validators:  []validator.String{stringvalidator.OneOf("member", "admin")},
			},
		},
	}
}

func (r *ServiceAccountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema()
}

func (r *ServiceAccountResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.RawtreeClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *client.RawtreeClient, got: %T", req.ProviderData),
		)
		return
	}
	r.client = c
}

// org returns the SDK client and the organization ID. It prefers the
// organization stored in state, so a changed provider organization does not
// redirect requests for an existing account.
func (r *ServiceAccountResource) org(ctx context.Context, m ServiceAccountModel) (*rawtree.Client, uuid.UUID, error) {
	sdk, err := r.client.User()
	if err != nil {
		return nil, uuid.Nil, err
	}
	id := m.OrganizationID.ValueString()
	if id == "" {
		if id, err = r.client.OrganizationID(ctx); err != nil {
			return nil, uuid.Nil, err
		}
	}
	orgID, err := uuid.Parse(id)
	return sdk, orgID, err
}

func (r *ServiceAccountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ServiceAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sdk, orgID, err := r.org(ctx, ServiceAccountModel{})
	if err != nil {
		resp.Diagnostics.AddError("Error resolving organization", err.Error())
		return
	}
	role := rawtree.ServiceAccountRole(plan.Role.ValueString())
	body := rawtree.CreateServiceAccount{Name: plan.Name.ValueString(), Role: &role}
	if d := plan.Description.ValueStringPointer(); d != nil {
		body.Description = client.Null(d)
	}
	var sa *rawtree.ServiceAccount
	cr, err := sdk.OrganizationsServiceAccountsCreateWithResponse(ctx, orgID, body)
	if err == nil {
		sa, err = client.Result("create service account", cr.StatusCode(), cr.Body, cr.JSON200)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error creating service account", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, toModel(*sa))...)
}

func (r *ServiceAccountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ServiceAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sdk, orgID, err := r.org(ctx, state)
	if err != nil {
		resp.Diagnostics.AddError("Error resolving organization", err.Error())
		return
	}
	// The API has no GET by ID: list and find.
	var list *[]rawtree.ServiceAccount
	lr, err := sdk.OrganizationsServiceAccountsListWithResponse(ctx, orgID)
	if err == nil {
		list, err = client.Result("list service accounts", lr.StatusCode(), lr.Body, lr.JSON200)
	}
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading service accounts", err.Error())
		return
	}
	for _, sa := range *list {
		if sa.Id.String() == state.ID.ValueString() {
			resp.Diagnostics.Append(resp.State.Set(ctx, toModel(sa))...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *ServiceAccountResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ServiceAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sdk, orgID, err := r.org(ctx, state)
	if err != nil {
		resp.Diagnostics.AddError("Error resolving organization", err.Error())
		return
	}
	id, err := uuid.Parse(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid service account ID", err.Error())
		return
	}
	role := rawtree.ServiceAccountRole(plan.Role.ValueString())
	var sa *rawtree.ServiceAccount
	ur, err := sdk.OrganizationsServiceAccountsUpdateRoleWithResponse(ctx, orgID, id, rawtree.UpdateServiceAccountRole{Role: role})
	if err == nil {
		sa, err = client.Result("update service account role", ur.StatusCode(), ur.Body, ur.JSON200)
	}
	if err != nil {
		detail := err.Error()
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && (apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden) {
			detail += " Use a first-party session for an organization administrator to change the role."
		}
		resp.Diagnostics.AddError("Error updating service account role", detail)
		return
	}
	if sa.Id != id || sa.OrganizationId != orgID || sa.Role != role {
		resp.Diagnostics.AddError("Unexpected service account response", "The API did not confirm the requested role for this service account. Refresh the resource before retrying.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, toModel(*sa))...)
}

func (r *ServiceAccountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ServiceAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sdk, orgID, err := r.org(ctx, state)
	if err != nil {
		resp.Diagnostics.AddError("Error resolving organization", err.Error())
		return
	}
	id, err := uuid.Parse(state.ID.ValueString())
	if err != nil {
		// An ID that is not a UUID cannot exist in the API.
		return
	}
	dr, err := sdk.OrganizationsServiceAccountsDelete(ctx, orgID, id)
	if err := client.Discard("delete service account", dr, err); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting service account", err.Error())
	}
}

func (r *ServiceAccountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func toModel(sa rawtree.ServiceAccount) ServiceAccountModel {
	return ServiceAccountModel{
		ID:             types.StringValue(sa.Id.String()),
		OrganizationID: types.StringValue(sa.OrganizationId.String()),
		Name:           types.StringValue(sa.Name),
		Description:    types.StringPointerValue(client.Value(sa.Description)),
		Role:           types.StringValue(string(sa.Role)),
	}
}

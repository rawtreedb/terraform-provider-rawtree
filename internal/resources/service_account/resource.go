package service_account

import (
	"context"
	"fmt"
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
		Description: "Manages a Tinybird RawTree service account in the provider organization. A change of role updates the service account in place. A change of name or description replaces it. Interactive use only: requires a user access token, which expires after 15 minutes and does not work in CI.",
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
				Description: "Stored organization role: member (default) or admin. API key and federation permissions are configured separately.",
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
// point Read or Delete at another organization.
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
	sa, err := find(ctx, sdk, orgID, state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading service accounts", err.Error())
		return
	}
	if sa == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, toModel(*sa))...)
}

// find returns the service account with this ID, or nil. The API has no GET by ID.
func find(ctx context.Context, sdk *rawtree.Client, orgID uuid.UUID, id string) (*rawtree.ServiceAccount, error) {
	lr, err := sdk.OrganizationsServiceAccountsListWithResponse(ctx, orgID)
	if err != nil {
		return nil, err
	}
	list, err := client.Result("list service accounts", lr.StatusCode(), lr.Body, lr.JSON200)
	if err != nil {
		return nil, err
	}
	for _, sa := range *list {
		if sa.Id.String() == id {
			return &sa, nil
		}
	}
	return nil, nil
}

// presetRoles has the predefined organization role that the API assigns to a
// new service account for each role.
var presetRoles = map[string]string{"member": "Contributor", "admin": "Organization Admin"}

// assignPreset moves the assigned organization role (role_id) from the preset
// of the current role to the preset of the new role, because the PATCH of role
// does not change it. A custom role or a missing assignment stays.
func assignPreset(ctx context.Context, sdk *rawtree.Client, orgID, id uuid.UUID, role string) error {
	sa, err := find(ctx, sdk, orgID, id.String())
	if err != nil || sa == nil {
		return err
	}
	assigned := client.Value(sa.RoleId)
	if assigned == nil {
		return nil
	}
	lr, err := sdk.OrganizationsRolesListWithResponse(ctx, orgID)
	if err != nil {
		return err
	}
	list, err := client.Result("list organization roles", lr.StatusCode(), lr.Body, lr.JSON200)
	if err != nil {
		return err
	}
	presets := map[string]uuid.UUID{}
	for _, r := range list.Roles {
		if r.Predefined {
			presets[r.Name] = r.Id
		}
	}
	if *assigned != presets[presetRoles[string(sa.Role)]] {
		return nil
	}
	target, ok := presets[presetRoles[role]]
	if !ok {
		return fmt.Errorf("the organization has no predefined role %q", presetRoles[role])
	}
	ar, err := sdk.OrganizationsRolesAssign(ctx, orgID, rawtree.RoleAssignment{
		TargetType: rawtree.AssignmentTargetServiceAccount,
		TargetId:   id,
		RoleId:     target,
	})
	return client.Discard("assign organization role", ar, err)
}

// Update changes the role, the only attribute that the API can update.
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
	// The assignment goes first. If it fails, role does not change, so the next
	// plan still shows the change.
	if err := assignPreset(ctx, sdk, orgID, id, plan.Role.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error updating service account role", err.Error())
		return
	}
	var sa *rawtree.ServiceAccount
	body := rawtree.UpdateServiceAccountRole{Role: rawtree.ServiceAccountRole(plan.Role.ValueString())}
	ur, err := sdk.OrganizationsServiceAccountsUpdateRoleWithResponse(ctx, orgID, id, body)
	if err == nil {
		sa, err = client.Result("update service account role", ur.StatusCode(), ur.Body, ur.JSON200)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error updating service account role", err.Error())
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

package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/objectvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/oapi-codegen/nullable"
	"github.com/rawtreedb/rawtree-sdk-go"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

var (
	_ resource.Resource                = &ClusterResource{}
	_ resource.ResourceWithConfigure   = &ClusterResource{}
	_ resource.ResourceWithImportState = &ClusterResource{}
	_ resource.ResourceWithModifyPlan  = &ClusterResource{}
)

// Cluster creation is asynchronous: Create polls until the cluster is ready.
var (
	pollInterval  = 15 * time.Second
	createTimeout = 30 * time.Minute
)

var sizePattern = regexp.MustCompile(`^[0-9]+:[0-9]+$`)

type ClusterResource struct {
	client *client.RawtreeClient
}

type ClusterModel struct {
	ID                 types.String    `tfsdk:"id"`
	Name               types.String    `tfsdk:"name"`
	RegionID           types.String    `tfsdk:"region_id"`
	Replicas           types.Int64     `tfsdk:"replicas"`
	MinSize            types.String    `tfsdk:"min_size"`
	MaxSize            types.String    `tfsdk:"max_size"`
	IdleTimeoutMinutes types.Int64     `tfsdk:"idle_timeout_minutes"`
	DeletionProtection types.Bool      `tfsdk:"deletion_protection"`
	S3Storage          *S3StorageModel `tfsdk:"s3_storage"`
	ExternalID         types.String    `tfsdk:"external_id"`
	ResourceTag        types.String    `tfsdk:"resource_tag"`
	Status             types.String    `tfsdk:"status"`
	DeploymentID       types.String    `tfsdk:"deployment_id"`
	CloudRegion        types.String    `tfsdk:"cloud_region"`
	RawtreeVersion     types.String    `tfsdk:"rawtree_version"`
	CreatedAt          types.String    `tfsdk:"created_at"`
}

type S3StorageModel struct {
	DataBucket    types.String `tfsdk:"data_bucket"`
	DataPath      types.String `tfsdk:"data_path"`
	BackupsBucket types.String `tfsdk:"backups_bucket"`
	BackupsPath   types.String `tfsdk:"backups_path"`
	RoleARN       types.String `tfsdk:"role_arn"`
}

func NewResource() resource.Resource {
	return &ClusterResource{}
}

func (r *ClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cluster"
}

func resourceSchema() schema.Schema {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	sizeValidators := []validator.String{stringvalidator.RegexMatches(sizePattern, "must be CPU_CORES:MEMORY_GIB, for example 2:8")}
	return schema.Schema{
		Description: "Manages a dedicated Tinybird RawTree cluster in the provider organization. Creation waits until the cluster is ready (up to 30 minutes). Interactive use only: requires a user access token, which expires after 15 minutes and does not work in CI.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Cluster ID.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				Description: "Cluster name. Can be changed in place.",
				Required:    true,
			},
			"region_id": schema.StringAttribute{
				Description: "Region to create the cluster in: its ID from `rtree cluster regions`, or its name or cloud region when only one region has it. The region cannot change after creation.",
				Required:    true,
			},
			"replicas": schema.Int64Attribute{
				Description: "Number of replicas. Cannot change after creation.",
				Required:    true,
			},
			"min_size": schema.StringAttribute{
				Description: "Initial and minimum size per replica as CPU_CORES:MEMORY_GIB, for example 2:8. `rtree cluster sizes` lists the valid sizes. Cannot change after creation.",
				Required:    true,
				Validators:  sizeValidators,
			},
			"max_size": schema.StringAttribute{
				Description:   "Maximum autoscaling size per replica as CPU_CORES:MEMORY_GIB. Defaults to min_size. Cannot change after creation.",
				Optional:      true,
				Computed:      true,
				Validators:    sizeValidators,
				PlanModifiers: keep,
			},
			"idle_timeout_minutes": schema.Int64Attribute{
				Description:   "Minutes without activity before the cluster pauses automatically: 0 disables idling, else 15 to 43200 (30 days). Defaults to the API default. Can be changed in place.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{int64validator.Any(int64validator.OneOf(0), int64validator.Between(15, 43200))},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"deletion_protection": schema.BoolAttribute{
				Description: "When true (the default), Terraform refuses to delete the cluster. This also blocks a replacement. Set it to false and apply before you destroy the cluster.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"s3_storage": schema.SingleNestedAttribute{
				Description: "Customer-owned S3 storage. Omit for RawTree-managed storage. Requires external_id. Storage settings cannot change after creation.",
				Optional:    true,
				// The API does not generate an external ID for customer storage.
				Validators: []validator.Object{objectvalidator.AlsoRequires(path.MatchRoot("external_id"))},
				Attributes: map[string]schema.Attribute{
					"data_bucket": schema.StringAttribute{
						Description: "S3 bucket for cluster data.",
						Required:    true,
					},
					"data_path": schema.StringAttribute{
						Description: "Path prefix in the data bucket.",
						Optional:    true,
						Computed:    true,
						Default:     stringdefault.StaticString(""),
					},
					"backups_bucket": schema.StringAttribute{
						Description: "S3 bucket for backups.",
						Required:    true,
					},
					"backups_path": schema.StringAttribute{
						Description: "Path prefix in the backups bucket.",
						Optional:    true,
						Computed:    true,
						Default:     stringdefault.StaticString(""),
					},
					"role_arn": schema.StringAttribute{
						Description: "IAM role ARN that RawTree assumes to access the buckets. Set this on the first apply after import. It cannot change once set.",
						Required:    true,
					},
				},
			},
			"external_id": schema.StringAttribute{
				Description:   "External ID that RawTree sends when it assumes the S3 storage role. Required with s3_storage, else generated when omitted. Cannot change after creation.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: keep,
			},
			"resource_tag": schema.StringAttribute{
				Description:   "Value of the rawtree.com/cluster AWS resource tag. Generated when omitted. Cannot change after creation.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: keep,
			},
			"status": schema.StringAttribute{
				Description:   "Lifecycle phase, for example ready, stopped or provisioning.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"deployment_id": schema.StringAttribute{
				Description:   "Regional deployment that serves the cluster.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"cloud_region": schema.StringAttribute{
				Description:   "Cloud region of the serving deployment.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"rawtree_version": schema.StringAttribute{
				Description:   "RawTree version the cluster runs.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"created_at": schema.StringAttribute{
				Description:   "Creation timestamp.",
				Computed:      true,
				PlanModifiers: keep,
			},
		},
	}
}

func (r *ClusterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema()
}

func (r *ClusterResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// The cluster API only updates the name and idle timeout. Reject other edits
// before Terraform can plan a replacement that would destroy the cluster data.
func (r *ClusterResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state types.Object
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	reject := func(p path.Path) {
		resp.Diagnostics.AddAttributeError(p, "Cluster setting cannot change",
			fmt.Sprintf("RawTree cannot change %s on an existing cluster. Restore the original value or define a separate cluster.", p))
	}
	check := func(p path.Path, next, old attr.Value) {
		if !next.IsUnknown() && !next.Equal(old) {
			reject(p)
		}
	}
	next, old := plan.Attributes(), state.Attributes()
	for _, name := range []string{"replicas", "min_size", "max_size", "external_id", "resource_tag"} {
		check(path.Root(name), next[name], old[name])
	}

	storage := path.Root("s3_storage")
	var plannedStorage, currentStorage types.Object
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, storage, &plannedStorage)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, storage, &currentStorage)...)
	if !plannedStorage.IsUnknown() && !plannedStorage.Equal(currentStorage) {
		if plannedStorage.IsNull() || currentStorage.IsNull() {
			reject(storage)
		} else {
			before := currentStorage.Attributes()
			for name, value := range plannedStorage.Attributes() {
				// RawTree omits the role ARN on import. Record it on the first apply.
				if name == "role_arn" && before[name].IsNull() {
					continue
				}
				check(storage.AtName(name), value, before[name])
			}
		}
	}

	// A region ID, name and cloud region can all select the same placement.
	region := path.Root("region_id")
	var plannedRegion, currentRegion types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, region, &plannedRegion)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, region, &currentRegion)...)
	if resp.Diagnostics.HasError() || plannedRegion.IsUnknown() || plannedRegion.Equal(currentRegion) {
		return
	}
	if r.client == nil {
		reject(region)
		return
	}
	planned, err := r.region(ctx, plannedRegion.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(region, "Cannot resolve cluster region", err.Error())
		return
	}
	current, err := r.region(ctx, currentRegion.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(region, "Cannot resolve current cluster region", err.Error())
		return
	}
	if planned.ID != current.ID {
		reject(region)
	}
}

func (r *ClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	region, err := r.region(ctx, plan.RegionID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error creating cluster", err.Error())
		return
	}
	// A nil deployment is the default deployment.
	dep := region.Deployment()
	if !region.Enabled {
		resp.Diagnostics.AddError("Error creating cluster", fmt.Sprintf("region %q is disabled", region.ID))
		return
	}

	if plan.MaxSize.IsUnknown() || plan.MaxSize.IsNull() {
		plan.MaxSize = plan.MinSize
	}
	regionID, err := uuid.Parse(region.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error creating cluster", fmt.Sprintf("region ID %q is not a UUID", region.ID))
		return
	}
	size := parseSize(plan.MinSize.ValueString())
	body := rawtree.CreateClusterRequest{
		Name:     plan.Name.ValueString(),
		RegionId: regionID,
		Replicas: int32(plan.Replicas.ValueInt64()),
		Size:     size,
		Autoscaling: nullable.NewNullableWithValue(rawtree.CreateClusterAutoscaling{
			MinSize: size,
			MaxSize: parseSize(plan.MaxSize.ValueString()),
		}),
	}
	if !plan.IdleTimeoutMinutes.IsUnknown() && !plan.IdleTimeoutMinutes.IsNull() {
		body.IdleTimeoutMinutes = nullable.NewNullableWithValue(plan.IdleTimeoutMinutes.ValueInt64())
	}
	if s := plan.S3Storage; s != nil {
		dataPath, backupsPath := s.DataPath.ValueString(), s.BackupsPath.ValueString()
		body.S3Storage = nullable.NewNullableWithValue(rawtree.S3StorageInput{
			Data:    rawtree.S3StorageDestinationInput{Bucket: s.DataBucket.ValueString(), Path: &dataPath},
			Backups: rawtree.S3StorageDestinationInput{Bucket: s.BackupsBucket.ValueString(), Path: &backupsPath},
			RoleArn: s.RoleARN.ValueString(),
		})
	}
	var access rawtree.S3StorageAccessInput
	if v := plan.ExternalID; !v.IsUnknown() && !v.IsNull() {
		access.ExternalId = nullable.NewNullableWithValue(v.ValueString())
	}
	if v := plan.ResourceTag; !v.IsUnknown() && !v.IsNull() {
		access.ResourceTag = nullable.NewNullableWithValue(v.ValueString())
	}
	if access.ExternalId != nil || access.ResourceTag != nil {
		body.S3StorageAccess = nullable.NewNullableWithValue(access)
	}

	var created *rawtree.ClusterItem
	sdk, route, err := r.client.DeploymentClient(ctx, dep)
	if err == nil {
		var cr *rawtree.ClustersCreateResp
		if cr, err = sdk.ClustersCreateWithResponse(ctx, nil, body, route); err == nil {
			created, err = client.Result("create cluster", cr.StatusCode(), cr.Body, cr.JSON200)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error creating cluster", err.Error())
		return
	}
	applyItem(&plan, created)
	// The API has created the cluster. Keep its ID and configured protection even if polling fails.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	item := created
	if !item.Status.Ready && item.Status.Phase != "error" {
		item, err = r.waitReady(ctx, routeOf(created, dep), created.Id)
	}
	if clusterGone(err) {
		resp.Diagnostics.AddError("Cluster disappeared during provisioning", err.Error())
		return
	}
	if err != nil {
		// A create error taints the cluster and schedules replacement. A failed
		// status check cannot tell us whether provisioning failed.
		resp.Diagnostics.AddWarning("Cluster readiness unconfirmed",
			fmt.Sprintf("RawTree created cluster %s. Terraform could not confirm readiness (%v). Check the cluster status before using it and run terraform plan to refresh it.", created.Id, err))
		return
	}
	applyItem(&plan, item)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if item.Status.Phase == "error" {
		detail := fmt.Sprintf("Cluster %s reported an error. %s", item.Id, item.Status.Message.GetOrEmpty())
		if plan.DeletionProtection.ValueBool() {
			detail += "\n\n" + protectedClusterRecovery
		}
		resp.Diagnostics.AddError("Cluster provisioning failed", detail)
	}
}

func (r *ClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	dep, err := r.deployment(ctx, &state)
	if err != nil {
		resp.Diagnostics.AddError("Error reading cluster", err.Error())
		return
	}
	item, err := r.get(ctx, dep, state.ID.ValueString())
	if clusterGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if statusPending(err) {
		// A 404 or 503 here means the status is not published, not that the cluster is deleted.
		resp.Diagnostics.AddWarning("Cluster status is not available", "The state was not refreshed: "+err.Error())
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading cluster", err.Error())
		return
	}
	applyItem(&state, item)
	importItem(&state, item)
	if state.RegionID.IsNull() {
		state.RegionID = r.regionOf(ctx, routeOf(item, dep))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var body rawtree.UpdateClusterRequest
	if !plan.Name.Equal(state.Name) {
		body.Name = nullable.NewNullableWithValue(plan.Name.ValueString())
	}
	if !plan.IdleTimeoutMinutes.IsUnknown() && !plan.IdleTimeoutMinutes.Equal(state.IdleTimeoutMinutes) {
		body.IdleTimeoutMinutes = nullable.NewNullableWithValue(plan.IdleTimeoutMinutes.ValueInt64())
	}
	changed := body.Name != nil || body.IdleTimeoutMinutes != nil

	dep, err := r.deployment(ctx, &state)
	if err != nil {
		resp.Diagnostics.AddError("Error updating cluster", err.Error())
		return
	}
	var item *rawtree.ClusterItem
	if changed {
		var sdk *rawtree.ClientWithResponses
		var route rawtree.RequestEditorFn
		if sdk, route, err = r.client.DeploymentClient(ctx, dep); err == nil {
			var ur *rawtree.ClustersUpdateResp
			if ur, err = sdk.ClustersUpdateWithResponse(ctx, state.ID.ValueString(), nil, body, route); err == nil {
				item, err = client.Result("update cluster", ur.StatusCode(), ur.Body, ur.JSON200)
			}
		}
	} else {
		item, err = r.get(ctx, dep, state.ID.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Error updating cluster", err.Error())
		return
	}
	// Drop the cached route of the old name, so resources that select the cluster by name resolve it again.
	r.client.ForgetCluster(state.ID.ValueString(), state.Name.ValueString())
	applyItem(&plan, item)
	// The PATCH response has no status snapshot, and the plan promises the last
	// values that were read: the next refresh updates them.
	plan.Status, plan.RawtreeVersion = state.Status, state.RawtreeVersion
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

const protectedClusterRecovery = "Deletion destroys all cluster data. Verify the cluster ID and status in RawTree before proceeding. " +
	"If Terraform marked the cluster as tainted, run `terraform untaint ADDRESS` first so Terraform can update it in place. " +
	"To allow deletion, set `deletion_protection = false` and apply only that change. " +
	"For replacement, restore `deletion_protection = true` in the configuration and run `terraform apply -replace=ADDRESS`. " +
	"Use the Terraform resource address for ADDRESS."

func (r *ClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Null (an import that was not applied) counts as protected.
	if state.DeletionProtection.IsNull() || state.DeletionProtection.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("deletion_protection"), "Cluster is protected from deletion",
			fmt.Sprintf("Cluster %s is protected. %s", state.ID.ValueString(), protectedClusterRecovery))
		return
	}

	dep, err := r.deployment(ctx, &state)
	if err != nil {
		resp.Diagnostics.AddError("Error deleting cluster", err.Error())
		return
	}
	// The API removes the cluster from listings at once and cleans up infrastructure asynchronously.
	sdk, route, err := r.client.DeploymentClient(ctx, dep)
	if err == nil {
		var dr *http.Response
		dr, err = sdk.ClustersDelete(ctx, state.ID.ValueString(), nil, route)
		err = client.Discard("delete cluster", dr, err)
	}
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting cluster", err.Error())
		return
	}
	r.client.ForgetCluster(state.ID.ValueString(), state.Name.ValueString())
}

// ImportState accepts the cluster ID. The API rejects a name on /v1/clusters/{id}.
func (r *ClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	dep, err := r.client.ClusterDeployment(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing cluster", err.Error())
		return
	}
	item, err := r.get(ctx, dep, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing cluster", err.Error())
		return
	}
	var state ClusterModel
	applyItem(&state, item)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// region finds a region of the provider organization by ID, name or cloud region.
func (r *ClusterResource) region(ctx context.Context, id string) (*client.Region, error) {
	if r.client.Organization == "" {
		return nil, errors.New("this operation needs an organization: set the provider 'organization' attribute or RAWTREE_ORG")
	}
	regions, err := r.client.Regions(ctx)
	if err != nil {
		return nil, err
	}
	return pickRegion(regions, id, r.client.Organization)
}

// errAmbiguousRegion reports a region name or cloud region that more than one region has.
var errAmbiguousRegion = errors.New("ambiguous region_id")

// pickRegion selects a region by ID, or by a name or cloud region that only one region has.
// Two regions can share both, for example two deployments in one cloud region, and a
// wrong choice puts the cluster in the wrong place.
func pickRegion(regions []client.Region, id, organization string) (*client.Region, error) {
	var found []client.Region
	for _, reg := range regions {
		if reg.ID == id {
			return &reg, nil
		}
		if reg.Name == id || reg.CloudRegion == id {
			found = append(found, reg)
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("region %q not found in organization %q; `rtree cluster regions` lists them", id, organization)
	case 1:
		return &found[0], nil
	}
	ids := make([]string, len(found))
	for i, reg := range found {
		ids[i] = reg.ID
	}
	return nil, fmt.Errorf("%w %q: it matches %d regions of organization %q. Set region_id to one of these region IDs: %s",
		errAmbiguousRegion, id, len(found), organization, strings.Join(ids, ", "))
}

// regionOf finds the region served by a deployment, for imported clusters.
func (r *ClusterResource) regionOf(ctx context.Context, dep *client.Deployment) types.String {
	regions, err := r.client.Regions(ctx)
	if err != nil {
		return types.StringNull()
	}
	for _, reg := range regions {
		if d := reg.Deployment(); d == nil && dep == nil || d != nil && dep != nil && *d == *dep {
			return types.StringValue(reg.ID)
		}
	}
	return types.StringNull()
}

// deployment returns the deployment that serves the cluster in state.
func (r *ClusterResource) deployment(ctx context.Context, state *ClusterModel) (*client.Deployment, error) {
	if r.client.Organization == "" {
		return nil, errors.New("this operation needs an organization: set the provider 'organization' attribute or RAWTREE_ORG")
	}
	if state.DeploymentID.ValueString() != "" && state.CloudRegion.ValueString() != "" {
		return &client.Deployment{ID: state.DeploymentID.ValueString(), Region: state.CloudRegion.ValueString()}, nil
	}
	if state.RegionID.ValueString() != "" {
		region, err := r.region(ctx, state.RegionID.ValueString())
		if err != nil {
			return nil, err
		}
		if dep := region.Deployment(); dep != nil {
			return dep, nil
		}
	}
	return r.client.ClusterDeployment(ctx, state.ID.ValueString())
}

func (r *ClusterResource) get(ctx context.Context, dep *client.Deployment, id string) (*rawtree.ClusterItem, error) {
	sdk, route, err := r.client.DeploymentClient(ctx, dep)
	if err != nil {
		return nil, err
	}
	gr, err := sdk.ClustersGetWithResponse(ctx, id, nil, route)
	if err != nil {
		return nil, err
	}
	return client.Result("read cluster", gr.StatusCode(), gr.Body, gr.JSON200)
}

// waitReady returns the observed ready or error phase. An error means the outcome is unknown.
func (r *ClusterResource) waitReady(ctx context.Context, dep *client.Deployment, id string) (*rawtree.ClusterItem, error) {
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	for {
		// The status publisher can be behind a new cluster: a 404 or 503 means "not yet".
		phase := "pending"
		item, err := r.get(ctx, dep, id)
		switch {
		case statusPending(err):
		case err != nil:
			return nil, err
		case item.Status.Ready || item.Status.Phase == "error":
			return item, nil
		default:
			phase = string(item.Status.Phase)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("cluster %s is still %s after %s: %w", id, phase, createTimeout, ctx.Err())
		case <-time.After(pollInterval):
		}
	}
}

// clusterGone reports the 404 that the API returns for a deleted cluster.
func clusterGone(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && apiErr.Message == "Cluster not found."
}

// statusPending reports a 404 or 503 for a cluster that exists but has no published status.
func statusPending(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && !clusterGone(err) &&
		(apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusServiceUnavailable)
}

// routeOf prefers the deployment the API reports for the cluster.
func routeOf(item *rawtree.ClusterItem, fallback *client.Deployment) *client.Deployment {
	if id, region := item.DeploymentId.GetOrEmpty(), item.CloudRegion.GetOrEmpty(); id != "" && region != "" {
		return &client.Deployment{ID: id, Region: region}
	}
	return fallback
}

// applyItem copies the fields the API reports back into the model.
func applyItem(m *ClusterModel, item *rawtree.ClusterItem) {
	m.ID = types.StringValue(item.Id)
	m.Name = keepNormalized(m.Name, item.Name, func(s string) string { return strings.ToLower(strings.TrimSpace(s)) })
	m.IdleTimeoutMinutes = types.Int64Value(item.IdleTimeoutMinutes)
	m.Status = types.StringValue(string(item.Status.Phase))
	m.DeploymentID = types.StringPointerValue(client.Value(item.DeploymentId))
	m.CloudRegion = types.StringPointerValue(client.Value(item.CloudRegion))
	m.RawtreeVersion = types.StringPointerValue(client.Value(item.RawtreeVersion))
	m.CreatedAt = types.StringValue(item.CreatedAt)
	if a := client.Value(item.S3StorageAccess); a != nil {
		m.ExternalID = types.StringValue(a.ExternalId)
		m.ResourceTag = types.StringValue(a.ResourceTag)
	} else {
		m.ExternalID = nullIfUnknown(m.ExternalID)
		m.ResourceTag = nullIfUnknown(m.ResourceTag)
	}
	if s := client.Value(item.S3Storage); s != nil {
		// The API lowercases buckets and trims slashes from paths: keep the original spelling to avoid a spurious diff.
		prev := m.S3Storage
		if prev == nil {
			prev = &S3StorageModel{}
		}
		bucket := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
		path := func(s string) string { return strings.Trim(strings.TrimSpace(s), "/") }
		m.S3Storage = &S3StorageModel{
			DataBucket:    keepNormalized(prev.DataBucket, s.Data.Bucket, bucket),
			DataPath:      keepNormalized(prev.DataPath, s.Data.Path, path),
			BackupsBucket: keepNormalized(prev.BackupsBucket, s.Backups.Bucket, bucket),
			BackupsPath:   keepNormalized(prev.BackupsPath, s.Backups.Path, path),
			RoleARN:       prev.RoleARN,
		}
	}
	if (m.MaxSize.IsUnknown() || m.MaxSize.IsNull()) && !m.MinSize.IsNull() {
		m.MaxSize = m.MinSize
	}
}

// importItem fills replicas and sizes only when state has none. Resources
// reported by a stopped or scaling cluster can differ from the configured sizes.
func importItem(m *ClusterModel, item *rawtree.ClusterItem) {
	res := client.Value(item.Resources)
	if res == nil {
		return
	}
	if m.Replicas.IsNull() {
		m.Replicas = types.Int64Value(int64(res.Replicas))
	}
	if size := client.Value(res.MinimumSize); m.MinSize.IsNull() && size != nil {
		m.MinSize = types.StringValue(formatSize(*size))
	}
	if size := client.Value(res.MaximumSize); m.MaxSize.IsNull() && size != nil {
		m.MaxSize = types.StringValue(formatSize(*size))
	}
}

// keepNormalized returns the prior value when the API value is its normalised form.
func keepNormalized(prior types.String, api string, normalize func(string) string) types.String {
	if !prior.IsNull() && !prior.IsUnknown() && normalize(prior.ValueString()) == api {
		return prior
	}
	return types.StringValue(api)
}

func nullIfUnknown(v types.String) types.String {
	if v.IsUnknown() {
		return types.StringNull()
	}
	return v
}

func parseSize(s string) rawtree.CreateClusterSize {
	cpu, mem, _ := strings.Cut(s, ":")
	c, _ := strconv.ParseInt(cpu, 10, 32)
	m, _ := strconv.ParseInt(mem, 10, 32)
	return rawtree.CreateClusterSize{CpuCores: int32(c), MemoryGib: int32(m)}
}

func formatSize(s rawtree.ClusterResourceSize) string {
	return fmt.Sprintf("%d:%d", int64(s.CpuCores), s.MemoryBytes>>30)
}

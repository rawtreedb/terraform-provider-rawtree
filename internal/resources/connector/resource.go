package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/oapi-codegen/nullable"
	"github.com/rawtreedb/rawtree-sdk-go"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

// The connector types share the API endpoints and differ in their settings and
// in the source of a destination. Resource has the shared code, and one model
// for each type (kafka.go, postgres.go, nats.go) has the typed attributes.
type Resource[M any, P interface {
	*M
	model
}] struct {
	client *client.RawtreeClient
	// typ is the connector type of the API.
	typ    string
	schema func() schema.Schema
}

// model is the type-specific part of a connector.
type model interface {
	base() *Base
	destinations() []DestinationModel
	setDestinations([]DestinationModel)
	// settings returns the API settings without the write-only values.
	settings() map[string]any
	// secrets adds the write-only values, on a model read from the configuration.
	secrets(settings map[string]any)
	// read copies the API settings into the model.
	read(r remote, item *rawtree.ConnectorItem)
}

// Base has the attributes that every connector type has.
type Base struct {
	ID                    types.String `tfsdk:"id"`
	Cluster               types.String `tfsdk:"cluster"`
	Name                  types.String `tfsdk:"name"`
	Status                types.String `tfsdk:"status"`
	CredentialsVersion    types.Int64  `tfsdk:"credentials_wo_version"`
	CredentialsConfigured types.Bool   `tfsdk:"credentials_configured"`
	Revision              types.Int64  `tfsdk:"revision"`
	CreatedAt             types.String `tfsdk:"created_at"`
	UpdatedAt             types.String `tfsdk:"updated_at"`
}

func (b *Base) base() *Base { return b }

// Target is the table that a destination writes to.
type Target struct {
	ID       types.String `tfsdk:"id"`
	Database types.String `tfsdk:"database"`
	Table    types.String `tfsdk:"table"`
}

// Batch is the batch settings object, which every connector type has.
type Batch struct {
	MaxEvents   types.Int64   `tfsdk:"max_events"`
	TimeoutSecs types.Float64 `tfsdk:"timeout_secs"`
}

// DestinationModel is a destination with the source fields of every connector
// type. The typed models convert to it, so the request code is shared.
type DestinationModel struct {
	Target
	Topics         []types.String
	GroupID        types.String
	PostgresTables []types.String
	InitialLoad    types.Bool
	NatsStream     types.String
	NatsConsumer   types.String
}

// destination is a ConnectorDestination; source fields are inline and depend on the type.
type destination struct {
	ID             string   `json:"id,omitempty"`
	Database       string   `json:"database"`
	Table          string   `json:"table"`
	Topics         []string `json:"topics,omitempty"`
	GroupID        *string  `json:"group_id,omitempty"`
	PostgresTables []string `json:"postgres_tables,omitempty"`
	InitialLoad    *bool    `json:"initial_load,omitempty"`
	NatsStream     *string  `json:"nats_stream,omitempty"`
	NatsConsumer   *string  `json:"nats_consumer,omitempty"`
}

func (r *Resource[M, P]) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.typ + "_connector"
}

// connectorSchema returns the schema of one connector type: the shared
// attributes, the settings of the type and the source fields of a destination.
func connectorSchema(source string, settings, destination map[string]schema.Attribute) schema.Schema {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Description:   "Connector ID.",
			Computed:      true,
			PlanModifiers: keep,
		},
		"cluster": schema.StringAttribute{
			Description:   "Cluster name or ID. Defaults to the provider cluster.",
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
		},
		"name": schema.StringAttribute{
			Description: "Connector name.",
			Required:    true,
		},
		"batch": schema.SingleNestedAttribute{
			Description: "Batch settings. The API default applies to each value that is not set.",
			Optional:    true,
			Attributes: map[string]schema.Attribute{
				"max_events":   schema.Int64Attribute{Description: "Maximum number of events in a batch, 1 to 100000.", Optional: true},
				"timeout_secs": schema.Float64Attribute{Description: "Maximum age of a batch in seconds, more than 0 and at most 60.", Optional: true},
			},
		},
		"credentials_wo_version": schema.Int64Attribute{
			Description: "Version of the write-only attributes. The API reads them only when it creates the connector, so a change of this value is refused.",
			Optional:    true,
		},
		"status": schema.StringAttribute{
			Description:   "active or paused.",
			Optional:      true,
			Computed:      true,
			Validators:    []validator.String{stringvalidator.OneOf("active", "paused")},
			PlanModifiers: keep,
		},
		"credentials_configured": schema.BoolAttribute{
			Description: "Whether the API holds credentials for the connector.",
			Computed:    true,
		},
		"revision": schema.Int64Attribute{
			Description: "Connector revision.",
			Computed:    true,
		},
		"created_at": schema.StringAttribute{
			Description:   "Creation timestamp.",
			Computed:      true,
			PlanModifiers: keep,
		},
		"updated_at": schema.StringAttribute{
			Description: "Last update timestamp.",
			Computed:    true,
		},
	}
	maps.Copy(attrs, settings)
	dest := map[string]schema.Attribute{
		"id":       schema.StringAttribute{Description: "Destination ID.", Computed: true},
		"database": schema.StringAttribute{Description: "Destination database.", Required: true},
		"table":    schema.StringAttribute{Description: "Destination table.", Required: true},
	}
	maps.Copy(dest, destination)
	attrs["destinations"] = schema.ListNestedAttribute{
		Description:  "Destination tables and the source that each one reads.",
		Required:     true,
		NestedObject: schema.NestedAttributeObject{Attributes: dest},
	}
	return schema.Schema{
		Description: "Manages a Tinybird RawTree connector that streams from " + source + " into RawTree tables. Interactive use only: requires a user access token, which expires after 15 minutes and does not work in CI.",
		Attributes:  attrs,
	}
}

// secretAttribute is a write-only string. Terraform does not store it in the state or the plan.
func secretAttribute(description string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Description: description + " Write-only: sent only when the connector is created. Requires Terraform 1.11 or later.",
		Optional:    true,
		Sensitive:   true,
		WriteOnly:   true,
		Validators:  validators,
	}
}

func (r *Resource[M, P]) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.schema()
}

func (r *Resource[M, P]) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *Resource[M, P]) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m := P(&plan)
	base := m.base()
	if base.Cluster.IsUnknown() || base.Cluster.IsNull() {
		base.Cluster = types.StringValue(r.client.Cluster)
	}

	settings := m.settings()
	P(&config).secrets(settings)
	body := rawtree.CreateConnectorRequest{
		Name:     base.Name.ValueString(),
		Type:     rawtree.ConnectorType(r.typ),
		Settings: settings,
	}
	recode(requestDestinations(m.destinations(), nil, true), &body.Destinations)
	wantStatus := base.Status.ValueString()
	var item *rawtree.ConnectorItem
	sdk, route, err := r.client.ClusterClient(ctx, base.Cluster.ValueString())
	if err == nil {
		// A new IAM role of an S3 connector can need some time before AWS accepts it.
		for deadline := time.Now().Add(iamWait); ; {
			var cr *rawtree.ConnectorsCreateResp
			if cr, err = sdk.ConnectorsCreateWithResponse(ctx, nil, body, route); err == nil {
				item, err = client.Result("create connector", cr.StatusCode(), cr.Body, cr.JSON201)
			}
			if err == nil || !strings.Contains(err.Error(), iamPropagation) || time.Now().After(deadline) || ctx.Err() != nil {
				break
			}
			time.Sleep(iamRetry)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error creating connector", err.Error())
		return
	}
	resp.Diagnostics.Append(r.applyItem(m, item)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The create request has no status, so pausing at creation is a second call.
	if wantStatus == "paused" && item.Status != "paused" {
		pause := rawtree.UpdateConnectorRequest{Status: nullable.NewNullableWithValue(rawtree.ConnectorStatus("paused"))}
		ur, err := sdk.ConnectorsUpdateWithResponse(ctx, item.Id, nil, pause, route)
		if err == nil {
			item, err = client.Result("pause connector", ur.StatusCode(), ur.Body, ur.JSON200)
		}
		if err != nil {
			resp.Diagnostics.AddError("Error pausing connector", err.Error())
			return
		}
		resp.Diagnostics.Append(r.applyItem(m, item)...)
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *Resource[M, P]) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state M
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m := P(&state)

	item, err := r.get(ctx, m.base())
	// A 404 for the cluster or the organization does not mean that the connector is gone.
	if client.IsAPIError(err, http.StatusNotFound, connectorNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading connector", err.Error())
		return
	}
	resp.Diagnostics.Append(r.applyItem(m, item)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource[M, P]) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m, old := P(&plan), P(&state)
	base, oldBase := m.base(), old.base()

	// The API changes only the name and the status. ModifyPlan refuses each other change.
	var body rawtree.UpdateConnectorRequest
	if !base.Name.Equal(oldBase.Name) {
		body.Name = nullable.NewNullableWithValue(base.Name.ValueString())
	}
	if !base.Status.IsUnknown() && !base.Status.Equal(oldBase.Status) {
		body.Status = nullable.NewNullableWithValue(rawtree.ConnectorStatus(base.Status.ValueString()))
	}

	var item *rawtree.ConnectorItem
	var err error
	if reflect.DeepEqual(body, rawtree.UpdateConnectorRequest{}) {
		// Nothing to send: read the connector for the computed attributes.
		item, err = r.get(ctx, oldBase)
	} else {
		var sdk *rawtree.ClientWithResponses
		var route rawtree.RequestEditorFn
		if sdk, route, err = r.client.ClusterClient(ctx, oldBase.Cluster.ValueString()); err == nil {
			var ur *rawtree.ConnectorsUpdateResp
			if ur, err = sdk.ConnectorsUpdateWithResponse(ctx, oldBase.ID.ValueString(), nil, body, route); err == nil {
				item, err = client.Result("update connector", ur.StatusCode(), ur.Body, ur.JSON200)
			}
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error updating connector", err.Error())
		return
	}
	resp.Diagnostics.Append(r.applyItem(m, item)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource[M, P]) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state M
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	base := P(&state).base()
	sdk, route, err := r.client.ClusterClient(ctx, base.Cluster.ValueString())
	// A connector can stop its imports before the API deletes it. Until then the
	// API returns 202, or 503 before API change #2819. Another DELETE is safe: it
	// repeats the same work.
	pending := false
	for deadline := time.Now().Add(deleteWait); err == nil; {
		var dr *http.Response
		dr, err = sdk.ConnectorsDelete(ctx, base.ID.ValueString(), nil, route)
		pending = err == nil && dr.StatusCode == http.StatusAccepted
		err = client.Discard("delete connector", dr, err)
		if !(pending || client.IsAPIError(err, http.StatusServiceUnavailable, connectorDeleting)) || time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
		time.Sleep(iamRetry)
		err = nil
	}
	if pending {
		err = fmt.Errorf("delete connector: the connector is still deleting after %s", deleteWait)
	}
	if err != nil && !client.IsAPIError(err, http.StatusNotFound, connectorNotFound) {
		resp.Diagnostics.AddError("Error deleting connector", err.Error())
	}
}

// ImportState accepts <cluster>/<connector_id>.
func (r *Resource[M, P]) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, id, ok := strings.Cut(req.ID, "/")
	if !ok || cluster == "" || id == "" {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("expected <cluster>/<connector_id>, got %q", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// iamPropagation is in the API hint of each S3 access error that a new IAM role or policy can cause.
const iamPropagation = "IAM changes can take a few seconds to propagate"

// The create retries the IAM errors every iamRetry, for at most iamWait. The
// delete retries for at most deleteWait.
var iamWait, deleteWait, iamRetry = 2 * time.Minute, 10 * time.Minute, 5 * time.Second

// connectorDeleting is the 503 message of the API before change #2819.
const connectorDeleting = "The S3 connector is deleting."

// connectorNotFound is the API message for a missing connector.
const connectorNotFound = "Connector not found."

func (r *Resource[M, P]) get(ctx context.Context, base *Base) (*rawtree.ConnectorItem, error) {
	sdk, route, err := r.client.ClusterClient(ctx, base.Cluster.ValueString())
	if err != nil {
		return nil, err
	}
	gr, err := sdk.ConnectorsGetWithResponse(ctx, base.ID.ValueString(), nil, route)
	if err != nil {
		return nil, err
	}
	return client.Result("read connector", gr.StatusCode(), gr.Body, gr.JSON200)
}

// recode converts between the flat destinations of the provider and the
// generated union types, through JSON.
// ponytail: both sides hold only strings, booleans and lists of them, so the conversion cannot fail.
func recode(in, out any) {
	b, _ := json.Marshal(in)
	_ = json.Unmarshal(b, out)
}

// matchSaved returns, for each destination, the index of the saved destination
// whose ID it keeps, or -1: the one with the same database and table, else the
// one at the same position.
func matchSaved(dests, saved []Target) []int {
	used := map[int]bool{}
	match := make([]int, len(dests))
	for j, d := range dests {
		match[j] = -1
		for i, s := range saved {
			if !used[i] && s.Database.Equal(d.Database) && s.Table.Equal(d.Table) {
				used[i], match[j] = true, i
				break
			}
		}
	}
	for j := range dests {
		if match[j] < 0 && j < len(saved) && !used[j] {
			used[j], match[j] = true, j
		}
	}
	return match
}

// ponytail: an error and not a replacement in the plan, until the cutover of a
// replaced connector has a review. Then add the paths to resp.RequiresReplace.
const immutableDetail = "The API can change only the name and the status of a connector. " +
	"A change of the settings, the destinations or the credentials needs a new connector. " +
	"A new connector does not keep the read position of the source and does not load older data again. " +
	"To continue, put the configuration back, or remove the connector from Terraform with a destroy and create it again."

var _ resource.ResourceWithModifyPlan = &Resource[KafkaModel, *KafkaModel]{}

// ModifyPlan refuses a change that the API cannot make in place. It also
// keeps the computed values that an update does not change, so the
// plan does not show them as "(known after apply)".
func (r *Resource[M, P]) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state map[string]tftypes.Value
	if req.Plan.Raw.As(&plan) != nil || req.State.Raw.As(&state) != nil {
		return
	}

	// The API changes only the name and the status of a connector. A plan that
	// replaces the connector, after a change of the cluster, has no such limit.
	var p, s M
	// A value that is not known at plan time counts as a change.
	changed := req.Plan.Get(ctx, &p).HasError() || req.State.Get(ctx, &s).HasError()
	if m, old := P(&p), P(&s); !changed {
		v, oldV := m.base().CredentialsVersion, old.base().CredentialsVersion
		changed = !reflect.DeepEqual(m.settings(), old.settings()) ||
			!reflect.DeepEqual(requestDestinations(m.destinations(), old.destinations(), false), requestDestinations(old.destinations(), old.destinations(), false)) ||
			(!oldV.IsNull() && !v.Equal(oldV))
		if oldV.IsNull() && !v.IsNull() {
			// An imported connector has no saved version, so the first value is not a change.
			resp.Diagnostics.AddAttributeWarning(path.Root("credentials_wo_version"), "Credentials are not sent",
				"Terraform saves this credentials_wo_version, but the connector keeps the credentials that it has.")
		}
	}
	if changed && len(resp.RequiresReplace) == 0 {
		resp.Diagnostics.AddError("Connector configuration cannot change in place", immutableDetail)
		return
	}

	// Only a change of the settings or of credentials_wo_version sends credentials to the API.
	settingsChange := false
	for k, v := range plan {
		switch k {
		case "destinations", "name", "status", "revision", "updated_at", "credentials_configured", "slot_owned":
		default:
			settingsChange = settingsChange || !v.Equal(state[k])
		}
	}
	if !settingsChange {
		for _, k := range []string{"credentials_configured", "slot_owned"} {
			if v, ok := plan[k]; ok && !v.IsKnown() {
				var saved types.Bool
				resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(k), &saved)...)
				resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(k), saved)...)
			}
		}
	}

	var planned, saved types.List
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("destinations"), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("destinations"), &saved)...)
	if resp.Diagnostics.HasError() || planned.IsUnknown() || planned.IsNull() || saved.IsNull() {
		return
	}
	// ok is false when a database or table is not known yet: the match at apply can then differ.
	targets := func(l types.List) (out []Target, ok bool) {
		for _, e := range l.Elements() {
			o, _ := e.(types.Object)
			db, _ := o.Attributes()["database"].(types.String)
			table, _ := o.Attributes()["table"].(types.String)
			if o.IsUnknown() || db.IsUnknown() || table.IsUnknown() {
				return nil, false
			}
			out = append(out, Target{Database: db, Table: table})
		}
		return out, true
	}
	dests, ok := targets(planned)
	old, _ := targets(saved)
	if !ok {
		return
	}
	elems := planned.Elements()
	for j, i := range matchSaved(dests, old) {
		if i < 0 {
			continue
		}
		o := elems[j].(types.Object)
		attrs := maps.Clone(o.Attributes())
		// Update sends these three values of the saved destination, and the API keeps them.
		for _, k := range []string{"id", "group_id", "initial_load"} {
			if v, ok := attrs[k]; ok && v.IsUnknown() {
				attrs[k] = saved.Elements()[i].(types.Object).Attributes()[k]
			}
		}
		elems[j] = types.ObjectValueMust(o.AttributeTypes(ctx), attrs)
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("destinations"), types.ListValueMust(planned.ElementType(ctx), elems))...)
}

// requestDestinations builds the request destinations. On update, a destination
// keeps the ID of the saved destination with the same database and table, else
// of the saved destination at the same position. The API then updates it in
// place and keeps its consumer group, instead of creating a new one.
func requestDestinations(dests, saved []DestinationModel, creating bool) []destination {
	targets := func(in []DestinationModel) []Target {
		out := make([]Target, len(in))
		for i, d := range in {
			out[i] = d.Target
		}
		return out
	}
	match := matchSaved(targets(dests), targets(saved))
	out := make([]destination, 0, len(dests))
	for j, d := range dests {
		req := destination{
			Database:       d.Database.ValueString(),
			Table:          d.Table.ValueString(),
			Topics:         stringSlice(d.Topics),
			GroupID:        knownString(d.GroupID),
			PostgresTables: stringSlice(d.PostgresTables),
			NatsStream:     knownString(d.NatsStream),
			NatsConsumer:   knownString(d.NatsConsumer),
		}
		if creating {
			req.InitialLoad = knownBool(d.InitialLoad)
		}
		if match[j] >= 0 {
			s := saved[match[j]]
			req.ID = s.ID.ValueString()
			// A destination added to an existing connector cannot ask for an initial load.
			req.InitialLoad = knownBool(d.InitialLoad)
			if req.GroupID == nil {
				req.GroupID = knownString(s.GroupID)
			}
			if req.InitialLoad == nil {
				req.InitialLoad = knownBool(s.InitialLoad)
			}
		}
		out = append(out, req)
	}
	return out
}

// applyItem copies the API response into the model.
func (r *Resource[M, P]) applyItem(m model, item *rawtree.ConnectorItem) diag.Diagnostics {
	var diags diag.Diagnostics
	if string(item.Type) != r.typ {
		diags.AddError("Wrong connector type", fmt.Sprintf("Connector %s has the type %s. Use the resource rawtree_%s_connector for it.", item.Id, item.Type, item.Type))
		return diags
	}
	base := m.base()
	// An imported connector has only its ID and cluster in state.
	imported := base.Name.IsNull()
	base.ID = types.StringValue(item.Id)
	// The API trims the name: keep the configured spelling when only that differs.
	if base.Name.IsNull() || base.Name.IsUnknown() || strings.TrimSpace(base.Name.ValueString()) != item.Name {
		base.Name = types.StringValue(item.Name)
	}
	base.Status = types.StringValue(string(item.Status))
	base.CredentialsConfigured = types.BoolValue(item.CredentialsConfigured)
	base.Revision = types.Int64Value(item.Revision)
	base.CreatedAt = types.StringValue(item.CreatedAt)
	base.UpdatedAt = types.StringValue(item.UpdatedAt)

	prior := m.destinations()
	var apiDests []destination
	recode(item.Destinations, &apiDests)
	dests := make([]DestinationModel, 0, len(apiDests))
	for i, d := range apiDests {
		// The API stores postgres tables as lowercase schema.table: keep the configured spelling.
		if i < len(prior) && samePostgresTables(prior[i].PostgresTables, d.PostgresTables) {
			d.PostgresTables = stringSlice(prior[i].PostgresTables)
		}
		dests = append(dests, DestinationModel{
			Target:         Target{ID: types.StringValue(d.ID), Database: types.StringValue(d.Database), Table: types.StringValue(d.Table)},
			Topics:         stringValues(d.Topics),
			GroupID:        types.StringPointerValue(d.GroupID),
			PostgresTables: stringValues(d.PostgresTables),
			InitialLoad:    types.BoolPointerValue(d.InitialLoad),
			NatsStream:     types.StringPointerValue(d.NatsStream),
			NatsConsumer:   types.StringPointerValue(d.NatsConsumer),
		})
	}
	m.setDestinations(dests)

	m.read(remote{item.Settings, imported}, item)
	return diags
}

// remote reads the settings that the API returns. An attribute that is null in
// the configuration stays null, because null means "the API default": the API
// returns its defaults, and those must not show as a change. An import has no
// configuration, so it reads all values.
type remote struct {
	m   map[string]any
	all bool
}

func (r remote) str(cur types.String, key string) types.String {
	if cur.IsNull() && !r.all {
		return cur
	}
	if v, ok := r.m[key].(string); ok {
		return types.StringValue(v)
	}
	return types.StringNull()
}

func (r remote) boolean(cur types.Bool, key string) types.Bool {
	if cur.IsNull() && !r.all {
		return cur
	}
	if v, ok := r.m[key].(bool); ok {
		return types.BoolValue(v)
	}
	return types.BoolNull()
}

func (r remote) int(cur types.Int64, key string) types.Int64 {
	if cur.IsNull() && !r.all {
		return cur
	}
	if v, ok := r.m[key].(float64); ok {
		return types.Int64Value(int64(v))
	}
	return types.Int64Null()
}

func (r remote) float(cur types.Float64, key string) types.Float64 {
	if cur.IsNull() && !r.all {
		return cur
	}
	if v, ok := r.m[key].(float64); ok {
		return types.Float64Value(v)
	}
	return types.Float64Null()
}

// sub returns a nested settings object. It reports false when the attribute
// must be null: the API does not have the object, or the configuration does
// not set it and this is not an import.
func (r remote) sub(key string, configured bool) (remote, bool) {
	m, ok := r.m[key].(map[string]any)
	return remote{m, r.all}, ok && (configured || r.all)
}

func (r remote) batch(cur *Batch) *Batch {
	s, ok := r.sub("batch", cur != nil)
	if !ok {
		return nil
	}
	if cur == nil {
		cur = &Batch{}
	}
	return &Batch{MaxEvents: s.int(cur.MaxEvents, "max_events"), TimeoutSecs: s.float(cur.TimeoutSecs, "timeout_secs")}
}

// put sets a key of the request settings when the value is known and not null.
func put(m map[string]any, key string, v attr.Value) {
	if v.IsNull() || v.IsUnknown() {
		return
	}
	switch v := v.(type) {
	case types.String:
		m[key] = v.ValueString()
	case types.Bool:
		m[key] = v.ValueBool()
	case types.Int64:
		m[key] = v.ValueInt64()
	case types.Float64:
		m[key] = v.ValueFloat64()
	}
}

// putBatch sets the batch settings, when the configuration has them.
func putBatch(m map[string]any, b *Batch) {
	if b == nil {
		return
	}
	batch := map[string]any{}
	put(batch, "max_events", b.MaxEvents)
	put(batch, "timeout_secs", b.TimeoutSecs)
	m["batch"] = batch
}

// samePostgresTables reports whether the API list is the normalised form of the configured list.
func samePostgresTables(configured []types.String, api []string) bool {
	if len(configured) == 0 || len(configured) != len(api) {
		return false
	}
	for i, c := range configured {
		ref := strings.ToLower(c.ValueString())
		if !strings.Contains(ref, ".") {
			ref = "public." + ref
		}
		if ref != api[i] {
			return false
		}
	}
	return true
}

func knownString(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	s := v.ValueString()
	return &s
}

func knownBool(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

func stringSlice(vs []types.String) []string {
	if vs == nil {
		return nil
	}
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.ValueString()
	}
	return out
}

func stringValues(vs []string) []types.String {
	if vs == nil {
		return nil
	}
	out := make([]types.String, len(vs))
	for i, v := range vs {
		out[i] = types.StringValue(v)
	}
	return out
}

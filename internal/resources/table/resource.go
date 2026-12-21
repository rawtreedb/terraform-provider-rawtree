package table

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/oapi-codegen/nullable"
	"github.com/rawtreedb/rawtree-sdk-go"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

var (
	_ resource.Resource                = &TableResource{}
	_ resource.ResourceWithConfigure   = &TableResource{}
	_ resource.ResourceWithImportState = &TableResource{}
	_ resource.ResourceWithModifyPlan  = &TableResource{}
)

type TableResource struct {
	client *client.RawtreeClient
}

func NewResource() resource.Resource {
	return &TableResource{}
}

type TableModel struct {
	ID               types.String `tfsdk:"id"`
	Database         types.String `tfsdk:"database"`
	Name             types.String `tfsdk:"name"`
	SortingKey       types.String `tfsdk:"sorting_key"`
	TTL              types.String `tfsdk:"ttl"`
	SettingsJSON     types.String `tfsdk:"settings_json"`
	ReplacingEnable  types.Bool   `tfsdk:"replacing_enable"`
	StoredSortingKey types.String `tfsdk:"stored_sorting_key"`
	StoredTTL        types.String `tfsdk:"stored_ttl"`
}

func (r *TableResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_table"
}

func (r *TableResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema()
}

func resourceSchema() schema.Schema {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		Description: "Manages a Tinybird RawTree table. Columns are created from ingested data.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "`<database>/<table>`.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"database": schema.StringAttribute{
				Description: "Database of the table. Defaults to the provider `database`, then to the API key's database.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description:   "Table name.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"sorting_key": schema.StringAttribute{
				Description:   "Comma-separated SQL sorting expressions. Empty lets the table pick a key per part. Existing parts keep the previous key until they are merged.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: keep,
			},
			"ttl": schema.StringAttribute{
				Description: "Row-deletion TTL expression, optionally followed by `DELETE WHERE <condition>`. The API cannot remove a TTL: after it is set, you can change it but not unset it.",
				Optional:    true,
			},
			"settings_json": schema.StringAttribute{
				Description:   "Engine settings as a JSON object of booleans, numbers or strings. Key order and whitespace are ignored. The API masks setting values, so changes made outside Terraform are not detected, and removing a key does not reset the setting.",
				Optional:      true,
				PlanModifiers: []planmodifier.String{settingsSemanticEqual{}},
			},
			"replacing_enable": schema.BoolAttribute{
				Description:   "Replace rows with the same sorting key on merge. Null when the table engine does not support it.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"stored_sorting_key": schema.StringAttribute{
				Description:   "Sorting key as the API stores it.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"stored_ttl": schema.StringAttribute{
				Description:   "TTL as the API stores it.",
				Computed:      true,
				PlanModifiers: keep,
			},
		},
	}
}

func (r *TableResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.RawtreeClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.RawtreeClient, got: %T", req.ProviderData))
		return
	}
	r.client = c
}

// ModifyPlan marks the stored expressions unknown when their inputs change.
func (r *TableResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state TableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(state.validateIdentity()...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.SortingKey.Equal(state.SortingKey) {
		plan.StoredSortingKey = types.StringUnknown()
	}
	if !plan.TTL.Equal(state.TTL) {
		plan.StoredTTL = types.StringUnknown()
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func (r *TableResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan TableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	database := plan.Database.ValueString()
	if plan.Database.IsUnknown() || database == "" {
		database = r.client.Database
	}
	name := plan.Name.ValueString()

	body := rawtree.CreateTableRequest{Name: name}
	// An empty database is left out, so the API key's database applies.
	if database != "" {
		body.Database.Set(database)
	}
	if known(plan.SortingKey) {
		body.SortingKey.Set(plan.SortingKey.ValueString())
	}
	if known(plan.TTL) {
		body.Ttl.Set(plan.TTL.ValueString())
	}
	if known(plan.SettingsJSON) {
		settings, err := parseSettings(plan.SettingsJSON.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("settings_json"), "Invalid settings_json", err.Error())
			return
		}
		if settings != nil {
			body.Settings = &settings
		}
	}
	cr, err := r.client.SDK.TablesCreateWithResponse(ctx, nil, body)
	if err == nil {
		err = client.Check("create table", cr.StatusCode(), cr.Body, cr.JSON201 != nil)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error creating table", err.Error())
		return
	}
	out := cr.JSON201
	// The API reports the database it used, which also covers the key's default.
	if out.Database != "" {
		database = out.Database
	}
	if !validTableIdentity(database, name) {
		resp.Diagnostics.AddError("Unknown table identity", "The API created the table but the provider could not determine a qualified ID. Verify the database and import the table as <database>/<table>.")
		return
	}
	plan.Database = types.StringValue(database)
	plan.ID = types.StringValue(tableID(database, name))
	applyMutation(&plan, out.SortingKey, client.Value(out.Ttl))
	// Set the state now so a failed settings call does not orphan the table.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)

	replacing, err := r.applyReplacing(ctx, database, name, plan.ReplacingEnable)
	if err != nil {
		resp.Diagnostics.AddError("Error updating table settings", err.Error())
		return
	}
	plan.ReplacingEnable = types.BoolPointerValue(replacing)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TableResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state TableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(state.validateIdentity()...)
	if resp.Diagnostics.HasError() {
		return
	}
	database := state.Database.ValueString()
	name := state.Name.ValueString()

	dr, err := r.client.SDK.TablesDescribeWithResponse(ctx, name, &rawtree.TablesDescribeParams{Database: optionalPtr(database)})
	if err == nil {
		err = client.Check("read table", dr.StatusCode(), dr.Body, dr.JSON200 != nil)
	}
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading table", err.Error())
		return
	}
	t := dr.JSON200.Table
	// Keep the configured expression while the stored form has not changed,
	// because the engine rewrites expressions (for example INTERVAL 1 DAY).
	if !equalPtr(state.StoredSortingKey, &t.SortingKey) {
		state.SortingKey = types.StringValue(t.SortingKey)
	}
	if !equalPtr(state.StoredTTL, client.Value(t.Ttl)) {
		state.TTL = types.StringPointerValue(client.Value(t.Ttl))
	}
	state.StoredSortingKey = types.StringValue(t.SortingKey)
	state.StoredTTL = types.StringPointerValue(client.Value(t.Ttl))

	replacing, err := r.replacingEnable(ctx, database, name)
	if err != nil {
		resp.Diagnostics.AddError("Error reading table settings", err.Error())
		return
	}
	state.ReplacingEnable = types.BoolPointerValue(replacing)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *TableResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state TableModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(state.validateIdentity()...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Database.Equal(state.Database) || !plan.Name.Equal(state.Name) {
		resp.Diagnostics.AddError("Table identity changed", "An in-place update must target the same database and table as the existing resource.")
		return
	}
	database := state.Database.ValueString()
	name := state.Name.ValueString()

	if plan.TTL.IsNull() && !state.TTL.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("ttl"), "A table TTL cannot be removed",
			"The RawTree API has no operation that removes a TTL. Keep `ttl` set, or replace the table (this deletes its data).")
		return
	}

	if known(plan.SortingKey) && plan.SortingKey.ValueString() == "" && state.SortingKey.ValueString() != "" {
		resp.Diagnostics.AddAttributeError(path.Root("sorting_key"), "A sorting key cannot be reset to empty",
			"The RawTree API accepts an empty sorting key only when the table is created. Keep `sorting_key` set, or replace the table (this deletes its data).")
		return
	}

	// The API accepts one configuration field per PATCH. Unset fields are left out of the body.
	var patches []rawtree.UpdateTableRequest
	if known(plan.SortingKey) && !plan.SortingKey.Equal(state.SortingKey) {
		patches = append(patches, rawtree.UpdateTableRequest{SortingKey: nullable.NewNullableWithValue(plan.SortingKey.ValueString())})
	}
	if !plan.TTL.Equal(state.TTL) {
		patches = append(patches, rawtree.UpdateTableRequest{Ttl: nullable.NewNullableWithValue(plan.TTL.ValueString())})
	}
	if !plan.SettingsJSON.Equal(state.SettingsJSON) && !plan.SettingsJSON.IsUnknown() {
		settings, err := parseSettings(plan.SettingsJSON.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("settings_json"), "Invalid settings_json", err.Error())
			return
		}
		if old, err := parseSettings(state.SettingsJSON.ValueString()); err == nil {
			for k := range old {
				if _, ok := settings[k]; !ok {
					resp.Diagnostics.AddAttributeWarning(path.Root("settings_json"), "Removed setting is not reset",
						fmt.Sprintf("Setting %q was removed from settings_json but the table keeps its current value. Reset it with ALTER TABLE ... RESET SETTING %s.", k, k))
				}
			}
		}
		if len(settings) > 0 {
			patches = append(patches, rawtree.UpdateTableRequest{Settings: &settings})
		}
	}

	// Save each applied field, so a later failure does not hide the earlier changes.
	done := state
	for _, body := range patches {
		ur, err := r.client.SDK.TablesUpdateWithResponse(ctx, name, &rawtree.TablesUpdateParams{Database: optionalPtr(database)}, body)
		if err == nil {
			err = client.Check("update table", ur.StatusCode(), ur.Body, ur.JSON200 != nil)
		}
		if err != nil {
			resp.Diagnostics.AddError("Error updating table", err.Error())
			return
		}
		out := ur.JSON200
		switch {
		case body.SortingKey.IsSpecified():
			done.SortingKey = plan.SortingKey
		case body.Ttl.IsSpecified():
			done.TTL = plan.TTL
		default:
			done.SettingsJSON = plan.SettingsJSON
		}
		done.StoredSortingKey = types.StringValue(out.SortingKey)
		done.StoredTTL = types.StringPointerValue(client.Value(out.Ttl))
		resp.Diagnostics.Append(resp.State.Set(ctx, &done)...)
	}
	plan.StoredSortingKey = done.StoredSortingKey
	plan.StoredTTL = done.StoredTTL

	replacing := plan.ReplacingEnable
	if replacing.Equal(state.ReplacingEnable) {
		replacing = types.BoolNull()
	}
	stored, err := r.applyReplacing(ctx, database, name, replacing)
	if err != nil {
		resp.Diagnostics.AddError("Error updating table settings", err.Error())
		return
	}
	plan.ReplacingEnable = types.BoolPointerValue(stored)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TableResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state TableModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(state.validateIdentity()...)
	if resp.Diagnostics.HasError() {
		return
	}
	dr, err := r.client.SDK.TablesDeleteWithResponse(ctx, state.Name.ValueString(), &rawtree.TablesDeleteParams{Database: optionalPtr(state.Database.ValueString())})
	if err == nil {
		// The delete response body is not used.
		err = client.Check("delete table", dr.StatusCode(), dr.Body, true)
	}
	// The API returns 400, not 404, when the table does not exist.
	if err != nil && !client.IsNotFound(err) && !client.IsAPIError(err, http.StatusBadRequest, "Table not found.") {
		resp.Diagnostics.AddError("Error deleting table", err.Error())
	}
}

// ImportState accepts `<database>/<table>` or `<table>` (provider database).
func (r *TableResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	database, name, ok := strings.Cut(req.ID, "/")
	if !ok {
		name = req.ID
		database = ""
		if r.client != nil {
			database = r.client.Database
		}
	}
	if !validTableIdentity(database, name) {
		resp.Diagnostics.AddError("Invalid table import ID", "Use <database>/<table>. A bare table name requires a provider database.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), tableID(database, name))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("database"), database)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}

// applyReplacing sets replacing_enable when it is known, then returns the
// effective value.
func (r *TableResource) applyReplacing(ctx context.Context, database, name string, value types.Bool) (*bool, error) {
	if known(value) {
		var body rawtree.UpdateTableSettingsRequest
		if err := body.FromUpdateTableSettingsRequest0(rawtree.UpdateTableSettingsRequest0{ReplacingEnable: value.ValueBool()}); err != nil {
			return nil, err
		}
		sr, err := r.client.SDK.TablesSettingsUpdateWithResponse(ctx, name, &rawtree.TablesSettingsUpdateParams{Database: optionalPtr(database)}, body)
		if err == nil {
			// The settings update response body is not used.
			err = client.Check("update table settings", sr.StatusCode(), sr.Body, true)
		}
		if err != nil {
			return nil, err
		}
	}
	return r.replacingEnable(ctx, database, name)
}

// replacingEnable reads replacing_enable from the table settings. Nil means
// that the table engine does not support it.
func (r *TableResource) replacingEnable(ctx context.Context, database, name string) (*bool, error) {
	gr, err := r.client.SDK.TablesSettingsGetWithResponse(ctx, name, &rawtree.TablesSettingsGetParams{Database: optionalPtr(database)})
	if err == nil {
		err = client.Check("read table settings", gr.StatusCode(), gr.Body, gr.JSON200 != nil)
	}
	if err != nil {
		return nil, err
	}
	return client.Value(gr.JSON200.ReplacingEnable), nil
}

// applyMutation stores the API form of the expressions. Configured values are
// kept so the state matches the plan; unknown ones take the API value.
func applyMutation(m *TableModel, sortingKey string, ttl *string) {
	if m.SortingKey.IsUnknown() {
		m.SortingKey = types.StringValue(sortingKey)
	}
	m.StoredSortingKey = types.StringValue(sortingKey)
	m.StoredTTL = types.StringPointerValue(ttl)
}

// parseSettings decodes settings_json and checks the value types the API accepts.
func parseSettings(s string) (map[string]rawtree.TableSettingValue, error) {
	if s == "" {
		return nil, nil
	}
	var settings map[string]any
	err := json.Unmarshal([]byte(s), &settings)
	if err != nil {
		return nil, fmt.Errorf("settings_json must be a JSON object: %w", err)
	}
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	values := make(map[string]rawtree.TableSettingValue, len(settings))
	for _, k := range keys {
		var v rawtree.TableSettingValue
		switch x := settings[k].(type) {
		case bool:
			err = v.FromTableSettingValue0(x)
		case float64:
			err = v.FromTableSettingValue1(x)
		case string:
			err = v.FromTableSettingValue2(x)
		default:
			return nil, fmt.Errorf("setting %q must be a boolean, number or string", k)
		}
		if err != nil {
			return nil, err
		}
		values[k] = v
	}
	return values, nil
}

// settingsSemanticEqual keeps the state value when the planned JSON decodes to
// the same settings, so key order and whitespace do not cause a diff.
type settingsSemanticEqual struct{}

func (settingsSemanticEqual) Description(context.Context) string {
	return "Ignores key order and whitespace in settings_json."
}

func (m settingsSemanticEqual) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (settingsSemanticEqual) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !known(req.PlanValue) || !known(req.StateValue) {
		return
	}
	var planned, stored any
	if json.Unmarshal([]byte(req.PlanValue.ValueString()), &planned) != nil || json.Unmarshal([]byte(req.StateValue.ValueString()), &stored) != nil {
		return
	}
	if reflect.DeepEqual(planned, stored) {
		resp.PlanValue = req.StateValue
	}
}

// optionalPtr omits the database parameter when it is empty, so the API key's database applies.
func optionalPtr(database string) *string {
	if database == "" {
		return nil
	}
	return &database
}

func tableID(database, name string) string {
	return database + "/" + name
}

func validTableIdentity(database, name string) bool {
	return strings.TrimSpace(database) != "" && strings.TrimSpace(name) != "" &&
		!strings.Contains(database, "/") && !strings.Contains(name, "/")
}

// Older imports could leave a bare ID even after an update recorded a different database.
func (m TableModel) validateIdentity() diag.Diagnostics {
	var diags diag.Diagnostics
	db, name := m.Database.ValueString(), m.Name.ValueString()
	if !validTableIdentity(db, name) || m.ID.ValueString() != tableID(db, name) {
		diags.AddError("Ambiguous table identity", "Verify the original database and table. Remove only the Terraform state binding and import the table again as <database>/<table>.")
	}
	return diags
}

func known(v interface {
	IsNull() bool
	IsUnknown() bool
}) bool {
	return !v.IsNull() && !v.IsUnknown()
}

// equalPtr compares a stored state value with an API value; both may be null.
func equalPtr(stored types.String, api *string) bool {
	if stored.IsNull() || stored.IsUnknown() {
		return api == nil
	}
	return api != nil && stored.ValueString() == *api
}

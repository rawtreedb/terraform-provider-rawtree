// Package query has the rawtree_query data source.
package query

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	rawtree "github.com/rawtreedb/rawtree-sdk-go"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

// maxRows keeps a large result out of the Terraform state.
const maxRows = 1000

var _ datasource.DataSourceWithConfigure = &DataSource{}

type DataSource struct {
	client *client.RawtreeClient
}

type model struct {
	SQL      types.String              `tfsdk:"sql"`
	Database types.String              `tfsdk:"database"`
	Rows     []map[string]types.String `tfsdk:"rows"`
}

// result is the JSON output format of the API.
type result struct {
	Data []map[string]json.RawMessage `json:"data"`
}

func NewDataSource() datasource.DataSource {
	return &DataSource{}
}

func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_query"
}

func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: fmt.Sprintf("Runs a read-only SQL query and returns its rows. Terraform runs the query in each plan and saves the rows in the state. A result of more than %d rows is an error.", maxRows),
		Attributes: map[string]schema.Attribute{
			"sql": schema.StringAttribute{
				Description: "The query. The API accepts SELECT, WITH, EXPLAIN and DESCRIBE.",
				Required:    true,
			},
			"database": schema.StringAttribute{
				Description: "The database the SQL runs in. Defaults to the provider database, else to the database of the API key.",
				Optional:    true,
			},
			"rows": schema.ListAttribute{
				Description: "The rows, each a map from column name to value. A string value is the string itself and a NULL is null. Each other value is its JSON text.",
				Computed:    true,
				ElementType: types.MapType{ElemType: types.StringType},
			},
		},
	}
}

func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.RawtreeClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.RawtreeClient, got: %T", req.ProviderData))
		return
	}
	d.client = c
}

func (d *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m model
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The GET operation of the API refuses each query that is not read-only.
	params := &rawtree.QueryRunReadOnlyParams{Sql: m.SQL.ValueString()}
	if db := d.client.DatabaseOr(m.Database.ValueString()); db != "" {
		params.Database = &db
	}
	var res *result
	qr, err := d.client.SDK.QueryRunReadOnlyWithResponse(ctx, params)
	if err == nil {
		// The generated type of the body is a union, so Result decodes the JSON format here.
		res, err = client.Result[result]("run query", qr.StatusCode(), qr.Body, nil)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error running query", err.Error())
		return
	}
	if len(res.Data) > maxRows {
		resp.Diagnostics.AddError("Query result is too large", fmt.Sprintf("The query returned %d rows and the maximum is %d. Add a LIMIT or an aggregation to the query.", len(res.Data), maxRows))
		return
	}
	m.Rows = make([]map[string]types.String, 0, len(res.Data))
	for _, row := range res.Data {
		out := make(map[string]types.String, len(row))
		for name, raw := range row {
			var s *string
			if json.Unmarshal(raw, &s) != nil {
				// Not a string and not null: a number, a boolean, an array or an object.
				text := string(raw)
				s = &text
			}
			out[name] = types.StringPointerValue(s)
		}
		m.Rows = append(m.Rows, out)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

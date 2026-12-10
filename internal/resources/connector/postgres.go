package connector

import (
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rawtreedb/rawtree-sdk-go"
	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

type PostgresModel struct {
	Base
	Host                types.String          `tfsdk:"host"`
	Port                types.Int64           `tfsdk:"port"`
	Database            types.String          `tfsdk:"database"`
	User                types.String          `tfsdk:"user"`
	Password            types.String          `tfsdk:"password_wo"`
	Publication         types.String          `tfsdk:"publication"`
	Slot                types.String          `tfsdk:"slot"`
	CreateSlotIfMissing types.Bool            `tfsdk:"create_slot_if_missing"`
	TLS                 *PostgresTLS          `tfsdk:"tls"`
	Batch               *Batch                `tfsdk:"batch"`
	SlotOwned           types.Bool            `tfsdk:"slot_owned"`
	Destinations        []PostgresDestination `tfsdk:"destinations"`
}

type PostgresTLS struct {
	CACertificate types.String `tfsdk:"ca_certificate"`
}

type PostgresDestination struct {
	Target
	Tables      []types.String `tfsdk:"tables"`
	InitialLoad types.Bool     `tfsdk:"initial_load"`
}

func NewPostgresResource() resource.Resource {
	return &Resource[PostgresModel, *PostgresModel]{typ: "postgres", schema: postgresSchema}
}

func postgresSchema() schema.Schema {
	return connectorSchema("a PostgreSQL publication", map[string]schema.Attribute{
		"host":        schema.StringAttribute{Description: "Hostname or IP address of the PostgreSQL server.", Required: true},
		"port":        schema.Int64Attribute{Description: "Port of the PostgreSQL server. The API default is 5432.", Optional: true},
		"database":    schema.StringAttribute{Description: "Source database.", Required: true},
		"user":        schema.StringAttribute{Description: "User with the replication privilege.", Required: true},
		"password_wo": secretAttribute("Password of the user."),
		"publication": schema.StringAttribute{Description: "Publication to read. It must exist: the connector does not create it.", Required: true},
		"slot":        schema.StringAttribute{Description: "Replication slot name: lowercase letters, digits and underscores.", Required: true},
		"create_slot_if_missing": schema.BoolAttribute{
			Description: "Create the slot on the first run if it does not exist. The API default is true, and the API also sets true when a destination asks for an initial load.",
			Optional:    true,
		},
		"tls": schema.SingleNestedAttribute{
			Description: "TLS settings.",
			Optional:    true,
			Attributes: map[string]schema.Attribute{
				"ca_certificate": schema.StringAttribute{Description: "PEM certificate bundle. When set, it is the only trusted certificate authority.", Required: true},
			},
		},
		"slot_owned": schema.BoolAttribute{
			Description: "Whether the platform created the replication slot and drops it on delete.",
			Computed:    true,
		},
	}, map[string]schema.Attribute{
		"tables": schema.ListAttribute{
			Description: "Source tables as schema.table.",
			Required:    true,
			ElementType: types.StringType,
		},
		"initial_load": schema.BoolAttribute{
			Description: "Copy the existing rows before streaming changes. Defaults to true, and only applies to destinations created with the connector.",
			Optional:    true,
			Computed:    true,
		},
	})
}

func (m *PostgresModel) destinations() []DestinationModel {
	out := make([]DestinationModel, len(m.Destinations))
	for i, d := range m.Destinations {
		out[i] = DestinationModel{Target: d.Target, PostgresTables: d.Tables, InitialLoad: d.InitialLoad}
	}
	return out
}

func (m *PostgresModel) setDestinations(dests []DestinationModel) {
	m.Destinations = make([]PostgresDestination, len(dests))
	for i, d := range dests {
		m.Destinations[i] = PostgresDestination{Target: d.Target, Tables: d.PostgresTables, InitialLoad: d.InitialLoad}
	}
}

func (m *PostgresModel) settings() map[string]any {
	s := map[string]any{}
	put(s, "host", m.Host)
	put(s, "port", m.Port)
	put(s, "database", m.Database)
	put(s, "user", m.User)
	put(s, "publication", m.Publication)
	put(s, "slot", m.Slot)
	put(s, "create_slot_if_missing", m.CreateSlotIfMissing)
	if m.TLS != nil {
		tls := map[string]any{}
		put(tls, "ca_certificate", m.TLS.CACertificate)
		s["tls"] = tls
	}
	putBatch(s, m.Batch)
	return s
}

func (m *PostgresModel) secrets(s map[string]any) {
	put(s, "password", m.Password)
}

func (m *PostgresModel) read(r remote, item *rawtree.ConnectorItem) {
	// The API trims and lowercases the host: keep the configured spelling when only that differs.
	if host := r.str(m.Host, "host"); strings.ToLower(strings.TrimSpace(m.Host.ValueString())) != host.ValueString() {
		m.Host = host
	}
	m.Port = r.int(m.Port, "port")
	m.Database = r.str(m.Database, "database")
	m.User = r.str(m.User, "user")
	m.Publication = r.str(m.Publication, "publication")
	m.Slot = r.str(m.Slot, "slot")
	// The API forces slot creation when a destination asks for an initial load.
	if create := r.boolean(m.CreateSlotIfMissing, "create_slot_if_missing"); m.CreateSlotIfMissing.IsNull() || m.CreateSlotIfMissing.ValueBool() || !create.ValueBool() {
		m.CreateSlotIfMissing = create
	}
	if s, ok := r.sub("tls", m.TLS != nil); ok {
		m.TLS = &PostgresTLS{CACertificate: s.str(types.StringValue(""), "ca_certificate")}
	} else {
		m.TLS = nil
	}
	m.Batch = r.batch(m.Batch)
	m.SlotOwned = types.BoolPointerValue(client.Value(item.SlotOwned))
}

package connector

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rawtreedb/rawtree-sdk-go"
)

type NatsModel struct {
	Base
	Servers      types.String      `tfsdk:"servers"`
	Auth         *NatsAuth         `tfsdk:"auth"`
	TLS          *NatsTLS          `tfsdk:"tls"`
	Batch        *Batch            `tfsdk:"batch"`
	Destinations []NatsDestination `tfsdk:"destinations"`
}

// NatsAuth is one of the three API strategies. The attributes that are set
// select the strategy: user (user_password), nkey (nkey), else token.
type NatsAuth struct {
	User     types.String `tfsdk:"user"`
	Password types.String `tfsdk:"password_wo"`
	Token    types.String `tfsdk:"token_wo"`
	Nkey     types.String `tfsdk:"nkey"`
	Seed     types.String `tfsdk:"seed_wo"`
}

type NatsTLS struct {
	Enabled types.Bool `tfsdk:"enabled"`
}

type NatsDestination struct {
	Target
	Stream   types.String `tfsdk:"stream"`
	Consumer types.String `tfsdk:"consumer"`
}

func NewNatsResource() resource.Resource {
	return &Resource[NatsModel, *NatsModel]{typ: "nats", schema: natsSchema}
}

func natsSchema() schema.Schema {
	sibling := func(names ...string) []path.Expression {
		out := make([]path.Expression, len(names))
		for i, n := range names {
			out[i] = path.MatchRelative().AtParent().AtName(n)
		}
		return out
	}
	return connectorSchema("NATS JetStream streams", map[string]schema.Attribute{
		"servers": schema.StringAttribute{
			Description: "NATS servers as a comma-separated list of nats:// or tls:// URLs, 1 to 32.",
			Required:    true,
		},
		"auth": schema.SingleNestedAttribute{
			Description: "Authentication with one of three methods: user and password_wo, token_wo, or nkey and seed_wo. Omit the block for a server without authentication.",
			Optional:    true,
			Attributes: map[string]schema.Attribute{
				"user": schema.StringAttribute{
					Description: "User name, for the user and password method.",
					Optional:    true,
					Validators:  []validator.String{stringvalidator.ConflictsWith(sibling("token_wo", "nkey", "seed_wo")...)},
				},
				"password_wo": secretAttribute("Password of the user.", stringvalidator.AlsoRequires(sibling("user")...)),
				"token_wo":    secretAttribute("Token, for the token method.", stringvalidator.ConflictsWith(sibling("user", "password_wo", "nkey", "seed_wo")...)),
				"nkey": schema.StringAttribute{
					Description: "Public NKey, for the NKey method.",
					Optional:    true,
					Validators:  []validator.String{stringvalidator.ConflictsWith(sibling("user", "password_wo", "token_wo")...)},
				},
				"seed_wo": secretAttribute("Seed of the NKey.", stringvalidator.AlsoRequires(sibling("nkey")...)),
			},
		},
		"tls": schema.SingleNestedAttribute{
			Description: "TLS settings. TLS verifies the server certificate and hostname.",
			Optional:    true,
			Attributes: map[string]schema.Attribute{
				"enabled": schema.BoolAttribute{Description: "Whether the connection uses TLS.", Required: true},
			},
		},
	}, map[string]schema.Attribute{
		"stream":   schema.StringAttribute{Description: "NATS stream to read.", Required: true},
		"consumer": schema.StringAttribute{Description: "Durable NATS consumer name.", Required: true},
	})
}

func (m *NatsModel) destinations() []DestinationModel {
	out := make([]DestinationModel, len(m.Destinations))
	for i, d := range m.Destinations {
		out[i] = DestinationModel{Target: d.Target, NatsStream: d.Stream, NatsConsumer: d.Consumer}
	}
	return out
}

func (m *NatsModel) setDestinations(dests []DestinationModel) {
	m.Destinations = make([]NatsDestination, len(dests))
	for i, d := range dests {
		m.Destinations[i] = NatsDestination{Target: d.Target, Stream: d.NatsStream, Consumer: d.NatsConsumer}
	}
}

func (m *NatsModel) settings() map[string]any {
	s := map[string]any{}
	put(s, "servers", m.Servers)
	if a := m.Auth; a != nil {
		auth := map[string]any{"strategy": "token"}
		if !a.User.IsNull() {
			auth["strategy"] = "user_password"
		} else if !a.Nkey.IsNull() {
			auth["strategy"] = "nkey"
		}
		put(auth, "user", a.User)
		put(auth, "nkey", a.Nkey)
		s["auth"] = auth
	}
	if m.TLS != nil {
		tls := map[string]any{}
		put(tls, "enabled", m.TLS.Enabled)
		s["tls"] = tls
	}
	putBatch(s, m.Batch)
	return s
}

func (m *NatsModel) secrets(s map[string]any) {
	if auth, ok := s["auth"].(map[string]any); ok && m.Auth != nil {
		put(auth, "password", m.Auth.Password)
		put(auth, "token", m.Auth.Token)
		put(auth, "seed", m.Auth.Seed)
	}
}

func (m *NatsModel) read(r remote, _ *rawtree.ConnectorItem) {
	m.Servers = r.str(m.Servers, "servers")
	if s, ok := r.sub("auth", m.Auth != nil); ok {
		// The API returns the strategy with its user or NKey. Read both, so that a change of the strategy shows.
		s.all = true
		m.Auth = &NatsAuth{User: s.str(types.StringNull(), "user"), Nkey: s.str(types.StringNull(), "nkey")}
	} else {
		m.Auth = nil
	}
	if s, ok := r.sub("tls", m.TLS != nil); ok {
		m.TLS = &NatsTLS{Enabled: s.boolean(types.BoolValue(false), "enabled")}
	} else {
		m.TLS = nil
	}
	m.Batch = r.batch(m.Batch)
}

package connector

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/rawtreedb/rawtree-sdk-go"
)

type KafkaModel struct {
	Base
	BootstrapServers types.String       `tfsdk:"bootstrap_servers"`
	AutoOffsetReset  types.String       `tfsdk:"auto_offset_reset"`
	TLS              *KafkaTLS          `tfsdk:"tls"`
	SASL             *KafkaSASL         `tfsdk:"sasl"`
	Batch            *Batch             `tfsdk:"batch"`
	Destinations     []KafkaDestination `tfsdk:"destinations"`
}

type KafkaTLS struct {
	Enabled           types.Bool   `tfsdk:"enabled"`
	VerifyCertificate types.Bool   `tfsdk:"verify_certificate"`
	VerifyHostname    types.Bool   `tfsdk:"verify_hostname"`
	CACertificate     types.String `tfsdk:"ca_certificate"`
	ClientCertificate types.String `tfsdk:"client_certificate"`
	ClientKey         types.String `tfsdk:"client_key_wo"`
}

type KafkaSASL struct {
	Mechanism types.String `tfsdk:"mechanism"`
	Username  types.String `tfsdk:"username"`
	Password  types.String `tfsdk:"password_wo"`
}

type KafkaDestination struct {
	Target
	Topics  []types.String `tfsdk:"topics"`
	GroupID types.String   `tfsdk:"group_id"`
}

func NewKafkaResource() resource.Resource {
	return &Resource[KafkaModel, *KafkaModel]{typ: "kafka", schema: kafkaSchema}
}

func kafkaSchema() schema.Schema {
	return connectorSchema("Kafka topics", map[string]schema.Attribute{
		"bootstrap_servers": schema.StringAttribute{
			Description: "Kafka brokers as a comma-separated list of host:port.",
			Required:    true,
		},
		"auto_offset_reset": schema.StringAttribute{
			Description: "Where a new consumer group starts: largest or smallest. The API default is largest.",
			Optional:    true,
			Validators:  []validator.String{stringvalidator.OneOf("largest", "smallest")},
		},
		"tls": schema.SingleNestedAttribute{
			Description: "TLS settings. Omit the block for a connection without TLS.",
			Optional:    true,
			Attributes: map[string]schema.Attribute{
				"enabled":            schema.BoolAttribute{Description: "Whether the connection uses TLS.", Required: true},
				"verify_certificate": schema.BoolAttribute{Description: "Whether to verify the broker certificate. The API default is true.", Optional: true},
				"verify_hostname":    schema.BoolAttribute{Description: "Whether to verify the broker hostname. The API default is true.", Optional: true},
				"ca_certificate":     schema.StringAttribute{Description: "PEM certificate bundle of the certificate authority.", Optional: true},
				"client_certificate": schema.StringAttribute{Description: "PEM client certificate, for mutual TLS.", Optional: true},
				"client_key_wo":      secretAttribute("PEM private key of the client certificate."),
			},
		},
		"sasl": schema.SingleNestedAttribute{
			Description: "SASL authentication. Omit the block for a connection without SASL.",
			Optional:    true,
			Attributes: map[string]schema.Attribute{
				"mechanism": schema.StringAttribute{
					Description: "PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512.",
					Required:    true,
					Validators:  []validator.String{stringvalidator.OneOf("PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512")},
				},
				"username": schema.StringAttribute{
					Description: "SASL username. The API does not return it, so the provider does not detect a change made outside Terraform.",
					Required:    true,
					Sensitive:   true,
				},
				"password_wo": secretAttribute("SASL password."),
			},
		},
	}, map[string]schema.Attribute{
		"topics": schema.ListAttribute{
			Description: "Kafka topics to read, 1 to 100.",
			Required:    true,
			ElementType: types.StringType,
		},
		"group_id": schema.StringAttribute{
			Description: "Kafka consumer group. Generated when omitted.",
			Optional:    true,
			Computed:    true,
		},
	})
}

func (m *KafkaModel) destinations() []DestinationModel {
	out := make([]DestinationModel, len(m.Destinations))
	for i, d := range m.Destinations {
		out[i] = DestinationModel{Target: d.Target, Topics: d.Topics, GroupID: d.GroupID}
	}
	return out
}

func (m *KafkaModel) setDestinations(dests []DestinationModel) {
	m.Destinations = make([]KafkaDestination, len(dests))
	for i, d := range dests {
		m.Destinations[i] = KafkaDestination{Target: d.Target, Topics: d.Topics, GroupID: d.GroupID}
	}
}

func (m *KafkaModel) settings() map[string]any {
	s := map[string]any{}
	put(s, "bootstrap_servers", m.BootstrapServers)
	put(s, "auto_offset_reset", m.AutoOffsetReset)
	if t := m.TLS; t != nil {
		tls := map[string]any{}
		put(tls, "enabled", t.Enabled)
		put(tls, "verify_certificate", t.VerifyCertificate)
		put(tls, "verify_hostname", t.VerifyHostname)
		put(tls, "ca_certificate", t.CACertificate)
		put(tls, "client_certificate", t.ClientCertificate)
		s["tls"] = tls
	}
	if a := m.SASL; a != nil {
		// The API accepts a sasl object only when it is enabled.
		sasl := map[string]any{"enabled": true}
		put(sasl, "mechanism", a.Mechanism)
		put(sasl, "username", a.Username)
		s["sasl"] = sasl
	}
	putBatch(s, m.Batch)
	return s
}

func (m *KafkaModel) secrets(s map[string]any) {
	if tls, ok := s["tls"].(map[string]any); ok && m.TLS != nil {
		put(tls, "client_key", m.TLS.ClientKey)
	}
	if sasl, ok := s["sasl"].(map[string]any); ok && m.SASL != nil {
		put(sasl, "password", m.SASL.Password)
	}
}

func (m *KafkaModel) read(r remote, _ *rawtree.ConnectorItem) {
	m.BootstrapServers = r.str(m.BootstrapServers, "bootstrap_servers")
	m.AutoOffsetReset = r.str(m.AutoOffsetReset, "auto_offset_reset")
	if s, ok := r.sub("tls", m.TLS != nil); ok {
		cur := KafkaTLS{}
		if m.TLS != nil {
			cur = *m.TLS
		}
		m.TLS = &KafkaTLS{
			Enabled:           s.boolean(cur.Enabled, "enabled"),
			VerifyCertificate: s.boolean(cur.VerifyCertificate, "verify_certificate"),
			VerifyHostname:    s.boolean(cur.VerifyHostname, "verify_hostname"),
			CACertificate:     s.str(cur.CACertificate, "ca_certificate"),
			ClientCertificate: s.str(cur.ClientCertificate, "client_certificate"),
		}
	} else {
		m.TLS = nil
	}
	if s, ok := r.sub("sasl", m.SASL != nil); ok {
		cur := KafkaSASL{}
		if m.SASL != nil {
			cur = *m.SASL
		}
		// The API never returns the username.
		m.SASL = &KafkaSASL{Mechanism: s.str(cur.Mechanism, "mechanism"), Username: cur.Username}
	} else {
		m.SASL = nil
	}
	m.Batch = r.batch(m.Batch)
}

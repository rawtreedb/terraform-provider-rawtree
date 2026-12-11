package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

type call struct {
	key string
	// query is "<organization ID header>/<cluster ID header>?<raw query>".
	query string
	body  map[string]any
}

// The fake API returns these items: secrets stripped, defaults added.
const (
	postgresItem = `"type": "postgres",
  "destinations": [{"id": "dest-1", "database": "shop", "table": "orders", "postgres_tables": ["public.orders"], "initial_load": true}],
  "settings": {"host": "db.example.com", "port": 5432, "database": "shop", "user": "rawtree", "publication": "pub", "slot": "rawtree_slot",
    "create_slot_if_missing": true, "batch": {"max_events": 1000, "timeout_secs": 1.0}},
  "slot_owned": true`
	kafkaItem = `"type": "kafka",
  "destinations": [{"id": "dest-1", "database": "default", "table": "events", "topics": ["events"], "group_id": "rawtree-dest-1"}],
  "settings": {"bootstrap_servers": "broker:9092", "auto_offset_reset": "largest",
    "tls": {"enabled": true, "verify_certificate": true, "verify_hostname": true},
    "sasl": {"enabled": true, "mechanism": "PLAIN"}, "batch": {"max_events": 1000, "timeout_secs": 1.0}}`
	natsItem = `"type": "nats",
  "destinations": [{"id": "dest-1", "database": "default", "table": "events", "nats_stream": "EVENTS", "nats_consumer": "reader"}],
  "settings": {"servers": "nats://nats.example.com:4222", "auth": {"strategy": "nkey", "nkey": "UABC"}, "batch": {"max_events": 1000, "timeout_secs": 1.0}}`
)

func newFakeAPI(t *testing.T, item string, getStatus int) (*[]call, string) {
	calls := &[]call{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The SDK decodes the organization and cluster lookups, so they need a JSON content type.
		w.Header().Set("Content-Type", "application/json")
		c := call{key: r.Method + " " + r.URL.Path, query: r.Header.Get("X-RawTree-Organization-Id") + "/" + r.Header.Get("X-RawTree-Cluster-Id") + "?" + r.URL.RawQuery}
		_ = json.NewDecoder(r.Body).Decode(&c.body)
		switch c.key {
		case "GET /v1/organizations":
			_, _ = w.Write([]byte(`{"organizations":[{"organization_id":"0b0e6a1c-6f0b-4c53-9d5e-3f0e3f6f7a11","name":"acme"}]}`))
			return
		case "GET /v1/regions":
			_, _ = w.Write([]byte(`{"regions":[{"id":"r-1","name":"Ireland","cloud_region":"eu-west-1","deployment_id":"abcd1234","enabled":true}]}`))
			return
		case "GET /v1/clusters":
			_, _ = w.Write([]byte(`{"clusters":[{"id":"c-1","name":"main"}]}`))
			return
		}
		*calls = append(*calls, c)
		status, revision := "active", 1
		switch c.key {
		case "POST /v1/connectors":
			w.WriteHeader(http.StatusCreated)
		case "PATCH /v1/connectors/conn-1":
			revision = 2
			if c.body["status"] == "paused" {
				status = "paused"
			}
		case "GET /v1/connectors/conn-1":
			if getStatus != http.StatusOK {
				w.WriteHeader(getStatus)
				_, _ = w.Write([]byte(`{"error":"not_found","message":"Connector not found."}`))
				return
			}
		case "DELETE /v1/connectors/conn-1":
			_, _ = w.Write([]byte(`{"deleted":true}`))
			return
		default:
			t.Errorf("unexpected request %s", c.key)
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"id": "conn-1", "name": "orders", "status": %q, "revision": %d, "credentials_configured": true,
  "created_at": "2026-11-24T10:00:00Z", "updated_at": "2026-11-24T10:00:00Z", %s}`, status, revision, item)
	}))
	t.Cleanup(srv.Close)
	return calls, srv.URL
}

// harness runs one connector type against the fake API.
type harness[M any, P interface {
	*M
	model
}] struct {
	t *testing.T
	r *Resource[M, P]
	s schema.Schema
}

func newHarness[M any, P interface {
	*M
	model
}](t *testing.T, res fwresource.Resource, apiURL string) harness[M, P] {
	r := res.(*Resource[M, P])
	r.client = client.New("", "jwt", apiURL, "acme", "main", "", "")
	return harness[M, P]{t, r, r.schema()}
}

func (h harness[M, P]) empty() tfsdk.State {
	return tfsdk.State{Schema: h.s, Raw: tftypes.NewValue(h.s.Type().TerraformType(context.Background()), nil)}
}

func (h harness[M, P]) state(m M) tfsdk.State {
	h.t.Helper()
	s := h.empty()
	if d := s.Set(context.Background(), &m); d.HasError() {
		h.t.Fatalf("state: %v", d)
	}
	return s
}

func (h harness[M, P]) model(s tfsdk.State) M {
	h.t.Helper()
	var m M
	if d := s.Get(context.Background(), &m); d.HasError() {
		h.t.Fatalf("state: %v", d)
	}
	return m
}

// create applies plan. config is the plan with the write-only values.
func (h harness[M, P]) create(plan, config M) M {
	h.t.Helper()
	resp := fwresource.CreateResponse{State: h.empty()}
	h.r.Create(context.Background(), fwresource.CreateRequest{Plan: tfsdk.Plan(h.state(plan)), Config: tfsdk.Config(h.state(config))}, &resp)
	if resp.Diagnostics.HasError() {
		h.t.Fatalf("create: %v", resp.Diagnostics)
	}
	return h.model(resp.State)
}

func (h harness[M, P]) update(plan, config, state M) M {
	h.t.Helper()
	resp := fwresource.UpdateResponse{State: h.empty()}
	h.r.Update(context.Background(), fwresource.UpdateRequest{Plan: tfsdk.Plan(h.state(plan)), Config: tfsdk.Config(h.state(config)), State: h.state(state)}, &resp)
	if resp.Diagnostics.HasError() {
		h.t.Fatalf("update: %v", resp.Diagnostics)
	}
	return h.model(resp.State)
}

func (h harness[M, P]) read(state tfsdk.State) fwresource.ReadResponse {
	resp := fwresource.ReadResponse{State: state}
	h.r.Read(context.Background(), fwresource.ReadRequest{State: state}, &resp)
	return resp
}

func (h harness[M, P]) imported() tfsdk.State {
	h.t.Helper()
	resp := fwresource.ImportStateResponse{State: h.empty()}
	h.r.ImportState(context.Background(), fwresource.ImportStateRequest{ID: "main/conn-1"}, &resp)
	if resp.Diagnostics.HasError() {
		h.t.Fatalf("import: %v", resp.Diagnostics)
	}
	return resp.State
}

func unknownBase(name string) Base {
	return Base{
		ID:                    types.StringUnknown(),
		Cluster:               types.StringUnknown(),
		Name:                  types.StringValue(name),
		Status:                types.StringUnknown(),
		CredentialsConfigured: types.BoolUnknown(),
		Revision:              types.Int64Unknown(),
		CreatedAt:             types.StringUnknown(),
		UpdatedAt:             types.StringUnknown(),
	}
}

func savedBase() Base {
	return Base{
		ID:                    types.StringValue("conn-1"),
		Cluster:               types.StringValue("main"),
		Name:                  types.StringValue("orders"),
		Status:                types.StringValue("active"),
		CredentialsConfigured: types.BoolValue(true),
		Revision:              types.Int64Value(1),
		CreatedAt:             types.StringValue("2026-11-24T10:00:00Z"),
		UpdatedAt:             types.StringValue("2026-11-24T10:00:00Z"),
	}
}

func target(id, database, table string) Target {
	t := Target{ID: types.StringUnknown(), Database: types.StringValue(database), Table: types.StringValue(table)}
	if id != "" {
		t.ID = types.StringValue(id)
	}
	return t
}

func postgresPlan() PostgresModel {
	return PostgresModel{
		Base:        unknownBase("orders"),
		Host:        types.StringValue("DB.example.com"),
		Database:    types.StringValue("shop"),
		User:        types.StringValue("rawtree"),
		Publication: types.StringValue("pub"),
		Slot:        types.StringValue("rawtree_slot"),
		SlotOwned:   types.BoolUnknown(),
		Destinations: []PostgresDestination{{
			Target:      target("", "shop", "orders"),
			Tables:      []types.String{types.StringValue("Orders")},
			InitialLoad: types.BoolUnknown(),
		}},
	}
}

func postgresSaved() PostgresModel {
	m := postgresPlan()
	m.Base = savedBase()
	m.SlotOwned = types.BoolValue(true)
	m.Destinations[0].ID = types.StringValue("dest-1")
	m.Destinations[0].InitialLoad = types.BoolValue(true)
	return m
}

func withPassword(m PostgresModel, password string) PostgresModel {
	m.Password = types.StringValue(password)
	return m
}

func TestPostgresCreateSendsPasswordAndKeepsItOutOfState(t *testing.T) {
	calls, url := newFakeAPI(t, postgresItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	m := h.create(postgresPlan(), withPassword(postgresPlan(), "s3cret"))

	if len(*calls) != 1 || (*calls)[0].key != "POST /v1/connectors" || (*calls)[0].query != "0b0e6a1c-6f0b-4c53-9d5e-3f0e3f6f7a11/c-1?" {
		t.Fatalf("unexpected calls %+v", *calls)
	}
	body := (*calls)[0].body
	settings := body["settings"].(map[string]any)
	if body["type"] != "postgres" || settings["password"] != "s3cret" || settings["host"] != "DB.example.com" {
		t.Errorf("unexpected request %v", body)
	}
	for _, k := range []string{"port", "create_slot_if_missing", "batch", "tls"} {
		if _, ok := settings[k]; ok {
			t.Errorf("%s is not configured, so the request must not have it: %v", k, settings)
		}
	}
	dest := body["destinations"].([]any)[0].(map[string]any)
	if _, ok := dest["id"]; ok || dest["postgres_tables"].([]any)[0] != "Orders" {
		t.Errorf("unexpected destination %v", dest)
	}

	if !m.Password.IsNull() {
		t.Error("the password must not be in state")
	}
	// The API lowercases the host and the table, and returns its defaults: none of that is a change.
	if m.Host.ValueString() != "DB.example.com" || m.Destinations[0].Tables[0].ValueString() != "Orders" ||
		!m.Port.IsNull() || !m.CreateSlotIfMissing.IsNull() || m.Batch != nil || m.TLS != nil {
		t.Errorf("state must keep the configuration: %+v", m)
	}
	if m.ID.ValueString() != "conn-1" || m.Cluster.ValueString() != "main" || m.Status.ValueString() != "active" ||
		m.Destinations[0].ID.ValueString() != "dest-1" || !m.Destinations[0].InitialLoad.ValueBool() || !m.SlotOwned.ValueBool() {
		t.Errorf("unexpected state %+v", m)
	}
}

func TestCreatePausedPatchesStatus(t *testing.T) {
	calls, url := newFakeAPI(t, postgresItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	p := postgresPlan()
	p.Status = types.StringValue("paused")
	m := h.create(p, p)
	if len(*calls) != 2 || (*calls)[1].key != "PATCH /v1/connectors/conn-1" || (*calls)[1].body["status"] != "paused" {
		t.Fatalf("unexpected calls %+v", *calls)
	}
	if m.Status.ValueString() != "paused" {
		t.Errorf("unexpected status %s", m.Status.ValueString())
	}
}

func TestUpdateRenameOnlySendsName(t *testing.T) {
	calls, url := newFakeAPI(t, postgresItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	p := postgresSaved()
	p.Name = types.StringValue("orders-v2")
	p.Destinations[0].ID = types.StringUnknown()
	p.Destinations[0].InitialLoad = types.BoolUnknown()
	h.update(p, withPassword(p, "x"), postgresSaved())
	if len(*calls) != 1 || len((*calls)[0].body) != 1 || (*calls)[0].body["name"] != "orders-v2" {
		t.Fatalf("unexpected calls %+v", *calls)
	}
}

func TestUpdateSettingsResendsPasswordAndKeepsDestinationIDs(t *testing.T) {
	calls, url := newFakeAPI(t, postgresItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	p := postgresSaved()
	p.Port = types.Int64Value(6432)
	p.Destinations[0].ID = types.StringUnknown()
	p.Destinations = append(p.Destinations, PostgresDestination{
		Target:      target("", "shop", "customers"),
		Tables:      []types.String{types.StringValue("public.customers")},
		InitialLoad: types.BoolUnknown(),
	})
	h.update(p, withPassword(p, "new"), postgresSaved())

	body := (*calls)[0].body
	settings := body["settings"].(map[string]any)
	if settings["password"] != "new" || settings["port"] != float64(6432) {
		t.Errorf("unexpected settings %v", settings)
	}
	dests := body["destinations"].([]any)
	first, second := dests[0].(map[string]any), dests[1].(map[string]any)
	if first["id"] != "dest-1" || first["initial_load"] != true {
		t.Errorf("existing destination should keep its id: %v", first)
	}
	if _, ok := second["id"]; ok {
		t.Errorf("new destination should not send an id: %v", second)
	}
	if _, ok := second["initial_load"]; ok {
		t.Errorf("a destination added later cannot ask for initial_load: %v", second)
	}
}

func TestCredentialsVersionResendsSettings(t *testing.T) {
	calls, url := newFakeAPI(t, postgresItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	p := postgresSaved()
	p.CredentialsVersion = types.Int64Value(2)
	h.update(p, withPassword(p, "rotated"), postgresSaved())
	settings, _ := (*calls)[0].body["settings"].(map[string]any)
	if len(*calls) != 1 || settings["password"] != "rotated" {
		t.Fatalf("unexpected calls %+v", *calls)
	}
}

func TestReadDetectsDriftAndRemovesMissing(t *testing.T) {
	_, url := newFakeAPI(t, postgresItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	saved := postgresSaved()
	saved.Host = types.StringValue("old.example.com")
	saved.Port = types.Int64Value(6432)
	saved.CreateSlotIfMissing = types.BoolValue(false)
	resp := h.read(h.state(saved))
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	m := h.model(resp.State)
	if m.Host.ValueString() != "db.example.com" || m.Port.ValueInt64() != 5432 {
		t.Errorf("drift not detected: %+v", m)
	}
	// The API forces slot creation for an initial load.
	if m.CreateSlotIfMissing.ValueBool() {
		t.Error("create_slot_if_missing must keep the configured false")
	}

	_, url = newFakeAPI(t, postgresItem, http.StatusNotFound)
	h = newHarness[PostgresModel](t, NewPostgresResource(), url)
	resp = h.read(h.state(postgresSaved()))
	if resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
		t.Errorf("expected removal, diags %v", resp.Diagnostics)
	}
}

func TestImportReadsAllSettings(t *testing.T) {
	_, url := newFakeAPI(t, postgresItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	resp := h.read(h.imported())
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	m := h.model(resp.State)
	if m.Name.ValueString() != "orders" || m.Host.ValueString() != "db.example.com" || m.Port.ValueInt64() != 5432 ||
		!m.CreateSlotIfMissing.ValueBool() || m.Batch == nil || m.Batch.MaxEvents.ValueInt64() != 1000 || m.Batch.TimeoutSecs.ValueFloat64() != 1 ||
		m.Destinations[0].Tables[0].ValueString() != "public.orders" {
		t.Errorf("an import must read all values: %+v", m)
	}

	bad := fwresource.ImportStateResponse{State: h.empty()}
	h.r.ImportState(context.Background(), fwresource.ImportStateRequest{ID: "conn-1"}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Error("expected an error for an ID without a cluster")
	}
}

func TestReadRefusesAnotherConnectorType(t *testing.T) {
	_, url := newFakeAPI(t, kafkaItem, http.StatusOK)
	h := newHarness[PostgresModel](t, NewPostgresResource(), url)
	resp := h.read(h.imported())
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics[0].Detail(), "rawtree_kafka_connector") {
		t.Errorf("expected an error that names the correct resource, got %v", resp.Diagnostics)
	}
}

func kafkaPlan() KafkaModel {
	return KafkaModel{
		Base:             unknownBase("orders"),
		BootstrapServers: types.StringValue("broker:9092"),
		TLS:              &KafkaTLS{Enabled: types.BoolValue(true)},
		SASL:             &KafkaSASL{Mechanism: types.StringValue("PLAIN"), Username: types.StringValue("app")},
		Destinations: []KafkaDestination{{
			Target:  target("", "default", "events"),
			Topics:  []types.String{types.StringValue("events")},
			GroupID: types.StringUnknown(),
		}},
	}
}

func TestKafkaSecretsAndUsername(t *testing.T) {
	calls, url := newFakeAPI(t, kafkaItem, http.StatusOK)
	h := newHarness[KafkaModel](t, NewKafkaResource(), url)
	config := kafkaPlan()
	config.TLS = &KafkaTLS{Enabled: types.BoolValue(true), ClientKey: types.StringValue("KEY")}
	config.SASL = &KafkaSASL{Mechanism: types.StringValue("PLAIN"), Username: types.StringValue("app"), Password: types.StringValue("pw")}
	m := h.create(kafkaPlan(), config)

	settings := (*calls)[0].body["settings"].(map[string]any)
	sasl, tls := settings["sasl"].(map[string]any), settings["tls"].(map[string]any)
	if sasl["enabled"] != true || sasl["username"] != "app" || sasl["password"] != "pw" || tls["client_key"] != "KEY" {
		t.Errorf("unexpected settings %v", settings)
	}
	if _, ok := settings["auto_offset_reset"]; ok {
		t.Errorf("auto_offset_reset is not configured: %v", settings)
	}
	// The API does not return the username, and the write-only values are not in state.
	if m.SASL.Username.ValueString() != "app" || !m.SASL.Password.IsNull() || !m.TLS.ClientKey.IsNull() {
		t.Errorf("unexpected sasl or tls state: %+v %+v", m.SASL, m.TLS)
	}
	if !m.AutoOffsetReset.IsNull() || !m.TLS.VerifyHostname.IsNull() || m.Batch != nil || m.Destinations[0].GroupID.ValueString() != "rawtree-dest-1" {
		t.Errorf("unexpected state %+v", m)
	}

	// An unchanged plan sends nothing: the username in state matches the plan.
	*calls = nil
	saved := m
	h.update(saved, config, saved)
	if len(*calls) != 1 || (*calls)[0].key != "GET /v1/connectors/conn-1" {
		t.Errorf("unexpected calls %+v", *calls)
	}

	// SASL removed outside Terraform shows as a change.
	_, url = newFakeAPI(t, strings.Replace(kafkaItem, `"sasl": {"enabled": true, "mechanism": "PLAIN"}, `, "", 1), http.StatusOK)
	h = newHarness[KafkaModel](t, NewKafkaResource(), url)
	if got := h.model(h.read(h.state(saved)).State); got.SASL != nil {
		t.Errorf("expected sasl to be null, got %+v", got.SASL)
	}
}

func TestNatsAuthStrategy(t *testing.T) {
	calls, url := newFakeAPI(t, natsItem, http.StatusOK)
	h := newHarness[NatsModel](t, NewNatsResource(), url)
	plan := NatsModel{
		Base:    unknownBase("orders"),
		Servers: types.StringValue("nats://nats.example.com:4222"),
		Auth:    &NatsAuth{Nkey: types.StringValue("UABC")},
		Destinations: []NatsDestination{{
			Target:   target("", "default", "events"),
			Stream:   types.StringValue("EVENTS"),
			Consumer: types.StringValue("reader"),
		}},
	}
	config := plan
	config.Auth = &NatsAuth{Nkey: types.StringValue("UABC"), Seed: types.StringValue("SUSEED")}
	m := h.create(plan, config)

	body := (*calls)[0].body
	auth := body["settings"].(map[string]any)["auth"].(map[string]any)
	dest := body["destinations"].([]any)[0].(map[string]any)
	if auth["strategy"] != "nkey" || auth["nkey"] != "UABC" || auth["seed"] != "SUSEED" || dest["nats_stream"] != "EVENTS" || dest["nats_consumer"] != "reader" {
		t.Errorf("unexpected request %v", body)
	}
	if m.Auth.Nkey.ValueString() != "UABC" || !m.Auth.Seed.IsNull() || !m.Auth.User.IsNull() || m.Destinations[0].Stream.ValueString() != "EVENTS" {
		t.Errorf("unexpected state %+v %+v", m.Auth, m.Destinations)
	}

	for strategy, a := range map[string]NatsAuth{"user_password": {User: types.StringValue("app")}, "token": {}} {
		if got := (&NatsModel{Auth: &a}).settings()["auth"].(map[string]any)["strategy"]; got != strategy {
			t.Errorf("expected the strategy %s, got %v", strategy, got)
		}
	}
}

func TestSchemas(t *testing.T) {
	for name, s := range map[string]schema.Schema{"kafka": kafkaSchema(), "postgres": postgresSchema(), "nats": natsSchema()} {
		if d := s.ValidateImplementation(context.Background()); d.HasError() {
			t.Fatalf("%s: invalid schema: %v", name, d)
		}
		for _, a := range []string{"cluster", "status"} {
			if !s.Attributes[a].IsOptional() || !s.Attributes[a].IsComputed() {
				t.Errorf("%s: %s should be optional and computed", name, a)
			}
		}
	}
	password := postgresSchema().Attributes["password_wo"]
	if !password.IsWriteOnly() || !password.IsSensitive() {
		t.Error("password_wo should be write-only and sensitive")
	}
	var id types.String
	h := newHarness[NatsModel](t, NewNatsResource(), "http://unused")
	s := h.imported()
	s.GetAttribute(context.Background(), path.Root("id"), &id)
	if id.ValueString() != "conn-1" {
		t.Errorf("got id %q", id.ValueString())
	}
}

func TestRetargetedDestinationKeepsItsID(t *testing.T) {
	dest := func(id, table string) DestinationModel {
		return DestinationModel{Target: Target{ID: types.StringValue(id), Database: types.StringValue("shop"), Table: types.StringValue(table)}}
	}
	saved := []DestinationModel{dest("d1", "orders"), dest("d2", "users")}
	// A renamed table keeps the ID at its position; the other matches by target.
	got := requestDestinations([]DestinationModel{dest("", "orders_v2"), dest("", "users")}, saved, false)
	if got[0].ID != "d1" || got[1].ID != "d2" {
		t.Errorf("unexpected IDs %q %q", got[0].ID, got[1].ID)
	}
	// A new destination after a removed one does not take the ID of another target.
	got = requestDestinations([]DestinationModel{dest("", "users"), dest("", "events")}, saved, false)
	if got[0].ID != "d2" || got[1].ID != "" {
		t.Errorf("unexpected IDs %q %q", got[0].ID, got[1].ID)
	}
}

func TestSamePostgresTables(t *testing.T) {
	conf := []types.String{types.StringValue("Orders"), types.StringValue("Sales.Items")}
	if !samePostgresTables(conf, []string{"public.orders", "sales.items"}) || samePostgresTables(conf, []string{"public.orders", "sales.other"}) {
		t.Error("the API form of a configured list must match, and a different table must not")
	}
}

func TestModifyPlanKeepsValuesThatAnUpdateDoesNotChange(t *testing.T) {
	ctx := context.Background()
	h := newHarness[PostgresModel](t, NewPostgresResource(), "http://unused.invalid")
	// What Terraform plans when the list changes: every computed value is unknown.
	plan := postgresSaved()
	plan.Name = types.StringValue("renamed")
	plan.Revision, plan.UpdatedAt = types.Int64Unknown(), types.StringUnknown()
	plan.CredentialsConfigured, plan.SlotOwned = types.BoolUnknown(), types.BoolUnknown()
	plan.Destinations = []PostgresDestination{
		{Target: target("", "shop", "customers"), Tables: []types.String{types.StringValue("customers")}, InitialLoad: types.BoolUnknown()},
		{Target: target("", "shop", "orders"), Tables: []types.String{types.StringValue("Orders")}, InitialLoad: types.BoolUnknown()},
	}
	run := func(plan PostgresModel) PostgresModel {
		t.Helper()
		resp := fwresource.ModifyPlanResponse{Plan: tfsdk.Plan(h.state(plan))}
		h.r.ModifyPlan(ctx, fwresource.ModifyPlanRequest{Plan: resp.Plan, State: h.state(postgresSaved())}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		return h.model(tfsdk.State(resp.Plan))
	}

	got := run(plan)
	// The saved destination moved to the second position and keeps its values.
	if d := got.Destinations[1]; d.ID.ValueString() != "dest-1" || !d.InitialLoad.ValueBool() {
		t.Errorf("saved destination: %+v", d)
	}
	if d := got.Destinations[0]; !d.ID.IsUnknown() || !d.InitialLoad.IsUnknown() {
		t.Errorf("new destination: %+v", d)
	}
	if !got.CredentialsConfigured.ValueBool() || !got.SlotOwned.ValueBool() {
		t.Errorf("credentials_configured %s, slot_owned %s", got.CredentialsConfigured, got.SlotOwned)
	}
	if !got.Revision.IsUnknown() || !got.UpdatedAt.IsUnknown() {
		t.Error("revision and updated_at change in each update: they must stay unknown")
	}

	// A settings change can send other credentials.
	plan.Host = types.StringValue("other.example.com")
	if got := run(plan); !got.CredentialsConfigured.IsUnknown() || !got.SlotOwned.IsUnknown() {
		t.Errorf("after a settings change: credentials_configured %s, slot_owned %s", got.CredentialsConfigured, got.SlotOwned)
	}
}

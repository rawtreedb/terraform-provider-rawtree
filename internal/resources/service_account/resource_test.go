package service_account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

const orgID = "11111111-1111-1111-1111-111111111111"

func newServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *ServiceAccountResource {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The SDK decodes the organization and cluster lookups, so they need a JSON content type.
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("unexpected Authorization header %q", r.Header.Get("Authorization"))
		}
		if r.URL.Path == "/v1/organizations" {
			_, _ = w.Write([]byte(`{"organizations":[{"organization_id":"` + orgID + `","name":"acme"}]}`))
			return
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return &ServiceAccountResource{client: client.New("", "token", srv.URL, "acme", "", "", "")}
}

func objectType() tftypes.Object {
	return resourceSchema().Type().TerraformType(context.Background()).(tftypes.Object)
}

// rawObject fills unset attributes with null.
func rawObject(vals map[string]tftypes.Value) tftypes.Value {
	typ := objectType()
	full := map[string]tftypes.Value{}
	for name, t := range typ.AttributeTypes {
		if v, ok := vals[name]; ok {
			full[name] = v
		} else {
			full[name] = tftypes.NewValue(t, nil)
		}
	}
	return tftypes.NewValue(typ, full)
}

func str(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }

func emptyState() tfsdk.State {
	return tfsdk.State{Schema: resourceSchema(), Raw: tftypes.NewValue(objectType(), nil)}
}

func TestCreate(t *testing.T) {
	r := newServer(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/v1/organizations/"+orgID+"/service-accounts" {
			t.Fatalf("unexpected request %s %s", req.Method, req.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(req.Body).Decode(&body)
		want := map[string]any{"name": "ci-deployer", "description": "GitHub Actions", "role": "member"}
		for k, v := range want {
			if body[k] != v {
				t.Errorf("body[%s] = %v, want %v", k, body[k], v)
			}
		}
		_, _ = w.Write([]byte(`{"id":"22222222-2222-2222-2222-222222222221","organization_id":"` + orgID + `","name":"ci-deployer","description":"GitHub Actions","role":"member"}`))
	})
	plan := tfsdk.Plan{Schema: resourceSchema(), Raw: rawObject(map[string]tftypes.Value{
		"id":              tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"organization_id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"name":            str("ci-deployer"),
		"description":     str("GitHub Actions"),
		"role":            str("member"),
	})}
	resp := &resource.CreateResponse{State: emptyState()}
	r.Create(context.Background(), resource.CreateRequest{Plan: plan}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("create: %v", resp.Diagnostics)
	}
	var got ServiceAccountModel
	resp.State.Get(context.Background(), &got)
	if got.ID.ValueString() != "22222222-2222-2222-2222-222222222221" || got.OrganizationID.ValueString() != orgID || got.Role.ValueString() != "member" {
		t.Errorf("unexpected state %+v", got)
	}
}

func TestReadFindsByIDAndRemovesMissing(t *testing.T) {
	r := newServer(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/v1/organizations/"+orgID+"/service-accounts" {
			t.Fatalf("unexpected request %s %s", req.Method, req.URL.Path)
		}
		_, _ = w.Write([]byte(`[{"id":"22222222-2222-2222-2222-222222222221","organization_id":"` + orgID + `","name":"ci-deployer","description":null,"role":"admin"}]`))
	})
	for _, tc := range []struct {
		id      string
		removed bool
	}{{"22222222-2222-2222-2222-222222222221", false}, {"22222222-2222-2222-2222-222222222222", true}} {
		// Import leaves organization_id null; Read resolves it from the provider.
		state := tfsdk.State{Schema: resourceSchema(), Raw: rawObject(map[string]tftypes.Value{"id": str(tc.id)})}
		resp := &resource.ReadResponse{State: state}
		r.Read(context.Background(), resource.ReadRequest{State: state}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("read: %v", resp.Diagnostics)
		}
		if got := resp.State.Raw.IsNull(); got != tc.removed {
			t.Fatalf("id %s: removed = %v, want %v", tc.id, got, tc.removed)
		}
		if tc.removed {
			continue
		}
		var got ServiceAccountModel
		resp.State.Get(context.Background(), &got)
		if got.Name.ValueString() != "ci-deployer" || got.Role.ValueString() != "admin" || !got.Description.IsNull() || got.OrganizationID.ValueString() != orgID {
			t.Errorf("unexpected state %+v", got)
		}
	}
}

func TestDelete(t *testing.T) {
	called := false
	r := newServer(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodDelete || req.URL.Path != "/v1/organizations/"+orgID+"/service-accounts/22222222-2222-2222-2222-222222222221" {
			t.Fatalf("unexpected request %s %s", req.Method, req.URL.Path)
		}
		called = true
		w.WriteHeader(http.StatusNotFound)
	})
	state := tfsdk.State{Schema: resourceSchema(), Raw: rawObject(map[string]tftypes.Value{
		"id": str("22222222-2222-2222-2222-222222222221"), "organization_id": str(orgID), "name": str("ci-deployer"), "role": str("member"),
	})}
	resp := &resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("delete should ignore 404: %v", resp.Diagnostics)
	}
	if !called {
		t.Fatal("DELETE not sent")
	}
}

func TestUpdateRoleInPlace(t *testing.T) {
	const (
		id          = "22222222-2222-2222-2222-222222222221"
		contributor = "33333333-3333-3333-3333-333333333331"
		orgAdmin    = "33333333-3333-3333-3333-333333333332"
		custom      = "33333333-3333-3333-3333-333333333333"
		base        = "/v1/organizations/" + orgID
	)
	for _, tc := range []struct {
		name, from, to, assigned string
		want                     string // the role ID of the assignment, or empty for none
		denied                   bool
	}{
		{name: "promotion", from: "member", to: "admin", assigned: contributor, want: orgAdmin},
		{name: "demotion", from: "admin", to: "member", assigned: orgAdmin, want: contributor},
		{name: "custom role stays", from: "admin", to: "member", assigned: custom},
		{name: "no assignment", from: "member", to: "admin"},
		{name: "assignment denied", from: "member", to: "admin", assigned: contributor, want: orgAdmin, denied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assigned, patched := "", false
			account := func(role string) string {
				roleID := "null"
				if tc.assigned != "" {
					roleID = `"` + tc.assigned + `"`
				}
				return `{"id":"` + id + `","organization_id":"` + orgID + `","name":"ci-deployer","role":"` + role + `","role_id":` + roleID + `}`
			}
			r := newServer(t, func(w http.ResponseWriter, req *http.Request) {
				var body map[string]any
				_ = json.NewDecoder(req.Body).Decode(&body)
				switch req.Method + " " + req.URL.Path {
				case "GET " + base + "/service-accounts":
					_, _ = w.Write([]byte("[" + account(tc.from) + "]"))
				case "GET " + base + "/roles":
					// The custom role has the name of a preset: only predefined roles count.
					_, _ = w.Write([]byte(`{"roles":[
						{"id":"` + contributor + `","name":"Contributor","predefined":true,"scopes_count":1,"assignable":true},
						{"id":"` + orgAdmin + `","name":"Organization Admin","predefined":true,"scopes_count":1,"assignable":true},
						{"id":"` + custom + `","name":"Contributor","predefined":false,"scopes_count":1,"assignable":true}]}`))
				case "PUT " + base + "/role-assignments":
					if patched {
						t.Error("the assignment must go before the PATCH")
					}
					if len(body) != 3 || body["target_type"] != "service_account" || body["target_id"] != id {
						t.Errorf("unexpected assignment %v", body)
					}
					assigned, _ = body["role_id"].(string)
					if tc.denied {
						w.WriteHeader(http.StatusForbidden)
						_, _ = w.Write([]byte(`{"error":"forbidden","message":"denied"}`))
						return
					}
					_, _ = w.Write([]byte("null"))
				case "PATCH " + base + "/service-accounts/" + id:
					patched = true
					if len(body) != 1 || body["role"] != tc.to {
						t.Errorf("unexpected body %v", body)
					}
					_, _ = w.Write([]byte(account(tc.to)))
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
				}
			})
			saved := map[string]tftypes.Value{"id": str(id), "organization_id": str(orgID), "name": str("ci-deployer"), "role": str(tc.from)}
			state := tfsdk.State{Schema: resourceSchema(), Raw: rawObject(saved)}
			saved["role"] = str(tc.to)
			plan := tfsdk.Plan{Schema: resourceSchema(), Raw: rawObject(saved)}
			resp := &resource.UpdateResponse{State: state}
			r.Update(context.Background(), resource.UpdateRequest{Plan: plan, State: state}, resp)
			if resp.Diagnostics.HasError() != tc.denied || patched == tc.denied {
				t.Fatalf("patched = %v, diagnostics %v", patched, resp.Diagnostics)
			}
			if assigned != tc.want {
				t.Errorf("assigned role %q, want %q", assigned, tc.want)
			}
			want := tc.to
			if tc.denied {
				want = tc.from
			}
			var got ServiceAccountModel
			resp.State.Get(context.Background(), &got)
			if got.Role.ValueString() != want || got.ID.ValueString() != id {
				t.Errorf("unexpected state %+v", got)
			}
		})
	}
}

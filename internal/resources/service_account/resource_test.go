package service_account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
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

func TestUpdateRole(t *testing.T) {
	const id = "22222222-2222-2222-2222-222222222221"
	ctx := context.Background()
	for _, tc := range []struct {
		name         string
		status       int
		returnedRole string
		wantError    string
	}{
		{"updated", http.StatusOK, "admin", ""},
		{"unchanged role", http.StatusOK, "member", "did not confirm"},
		{"session required", http.StatusUnauthorized, "", "first-party"},
		{"admin required", http.StatusForbidden, "", "first-party"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			r := newServer(t, func(w http.ResponseWriter, req *http.Request) {
				calls++
				if req.Method != http.MethodPatch || req.URL.Path != "/v1/organizations/"+orgID+"/service-accounts/"+id || req.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
				}
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body) != 1 || body["role"] != "admin" {
					t.Errorf("expected a role-only patch, got %v, %v", body, err)
				}
				w.WriteHeader(tc.status)
				if tc.status != http.StatusOK {
					_, _ = w.Write([]byte(`{"message":"Access denied."}`))
					return
				}
				_, _ = w.Write([]byte(`{"id":"` + id + `","organization_id":"` + orgID + `","name":"ci","role":"` + tc.returnedRole + `"}`))
			})
			state := tfsdk.State{Schema: resourceSchema(), Raw: rawObject(map[string]tftypes.Value{
				"id": str(id), "organization_id": str(orgID), "name": str("ci"), "role": str("member"),
			})}
			plan := tfsdk.Plan(state)
			var m ServiceAccountModel
			if d := state.Get(ctx, &m); d.HasError() {
				t.Fatal(d)
			}
			m.Role = types.StringValue("admin")
			if d := plan.Set(ctx, &m); d.HasError() {
				t.Fatal(d)
			}
			resp := resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{State: state, Plan: plan}, &resp)
			if calls != 1 {
				t.Fatalf("got %d requests, want a single PATCH", calls)
			}
			if tc.wantError == "" {
				if resp.Diagnostics.HasError() || !resp.State.Raw.Equal(plan.Raw) {
					t.Fatalf("unexpected state %v, diagnostics %v", resp.State.Raw, resp.Diagnostics)
				}
			} else if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), tc.wantError) {
				t.Fatalf("expected unchanged state and %q, got %v, %v", tc.wantError, resp.State.Raw, resp.Diagnostics)
			}
		})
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

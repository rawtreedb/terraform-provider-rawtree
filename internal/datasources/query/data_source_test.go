package query

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

func TestRead(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method != http.MethodGet || r.URL.Path != "/v1/query" || q.Get("database") != "shop":
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		case q.Get("sql") == "many":
			_, _ = fmt.Fprintf(w, `{"data":[%s{}]}`, strings.Repeat("{},", maxRows))
		case q.Get("sql") == "bad":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"error":"Syntax error."}`)
		default:
			_, _ = fmt.Fprint(w, `{"meta":[],"rows":1,"data":[{"name":"a \"b\"","n":3,"big":"18446744073709551615","none":null,"tags":["x"]}]}`)
		}
	}))
	defer srv.Close()

	d := &DataSource{client: client.New("rt_test", "", srv.URL, "", "", "shop", "")}
	var s datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &s)
	read := func(sql string) (model, datasource.ReadResponse) {
		m := model{SQL: types.StringValue(sql), Database: types.StringNull()}
		config := tfsdk.State{Schema: s.Schema, Raw: tftypes.NewValue(s.Schema.Type().TerraformType(ctx), nil)}
		if diags := config.Set(ctx, &m); diags.HasError() {
			t.Fatal(diags)
		}
		resp := datasource.ReadResponse{State: config}
		d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(config)}, &resp)
		var got model
		resp.State.Get(ctx, &got)
		return got, resp
	}

	got, resp := read("SELECT 1")
	if resp.Diagnostics.HasError() || len(got.Rows) != 1 {
		t.Fatalf("rows %v, diagnostics %v", got.Rows, resp.Diagnostics)
	}
	row := got.Rows[0]
	for name, want := range map[string]string{"name": `a "b"`, "n": "3", "big": "18446744073709551615", "tags": `["x"]`} {
		if row[name].ValueString() != want {
			t.Errorf("%s: got %s, want %s", name, row[name], want)
		}
	}
	if !row["none"].IsNull() {
		t.Errorf("a NULL must be null, got %s", row["none"])
	}
	for _, sql := range []string{"bad", "many"} {
		if _, resp := read(sql); !resp.Diagnostics.HasError() {
			t.Errorf("%s: the read must fail", sql)
		}
	}
}

package provider

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/rawtreedb/terraform-provider-rawtree/internal/client"
)

// accAccessTokenEnv fails the test when a variable of the access-token tests
// is not set. The tests use an existing cluster and never create one.
func accAccessTokenEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"RAWTREE_ACCESS_TOKEN", "RAWTREE_ORG", "RAWTREE_CLUSTER", "RAWTREE_DATABASE"} {
		if os.Getenv(name) == "" {
			t.Fatalf("%s must be set for the access-token acceptance tests", name)
		}
	}
	if strings.HasPrefix(os.Getenv("RAWTREE_ACCESS_TOKEN"), "rt_") {
		t.Fatal("RAWTREE_ACCESS_TOKEN contains an API key (rt_...): these tests need a user access token or session token")
	}
}

// accOrganizationConfig declares a service account, a federation issuer and a
// rule that joins them. The rule goes into the cluster from RAWTREE_CLUSTER.
func accOrganizationConfig(name, description, role string, enabled bool) string {
	return fmt.Sprintf(`
resource "rawtree_service_account" "test" {
  name        = %[1]q
  description = %[2]q
  role        = %[5]q
}

resource "rawtree_federation_issuer" "test" {
  name        = %[1]q
  description = %[2]q
  issuer_url  = "https://token.actions.githubusercontent.com"
}

resource "rawtree_federation_rule" "test" {
  name              = %[1]q
  description       = %[2]q
  issuer_id         = rawtree_federation_issuer.test.id
  allowed_audiences = ["https://github.com/rawtree-acc-test"]
  # No GitHub repository has ID 0, so no real workflow can match this rule.
  claim_conditions  = { repository_id = "0" }
  principal_type    = "service_account"
  principal_id      = rawtree_service_account.test.id
  permission        = "read_only"
  database          = %[3]q
  enabled           = %[4]t
}
`, name, description, os.Getenv("RAWTREE_DATABASE"), enabled, role)
}

func TestAccOrganizationResources(t *testing.T) {
	// Names allow only lowercase letters, digits and hyphens.
	name := "acc-test-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlpha)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accAccessTokenEnv(t) },
		ProtoV6ProviderFactories: TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: accOrganizationConfig(name, "first", "member", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rawtree_service_account.test", "role", "member"),
					resource.TestCheckResourceAttr("rawtree_federation_issuer.test", "jwks_source", "discovery"),
					resource.TestCheckResourceAttrSet("rawtree_federation_rule.test", "cluster_id"),
					resource.TestCheckResourceAttrPair("rawtree_federation_rule.test", "principal_id", "rawtree_service_account.test", "id"),
				),
			},
			{
				Config: accOrganizationConfig(name, "first", "admin", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("rawtree_service_account.test", plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction("rawtree_federation_rule.test", plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rawtree_service_account.test", "role", "admin"),
					resource.TestCheckResourceAttrPair("rawtree_federation_rule.test", "principal_id", "rawtree_service_account.test", "id"),
				),
			},
			// A description change still replaces the account.
			{
				Config: accOrganizationConfig(name, "second", "member", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rawtree_service_account.test", "description", "second"),
					resource.TestCheckResourceAttr("rawtree_federation_issuer.test", "description", "second"),
					resource.TestCheckResourceAttr("rawtree_federation_rule.test", "enabled", "false"),
					resource.TestCheckResourceAttrPair("rawtree_federation_rule.test", "principal_id", "rawtree_service_account.test", "id"),
				),
			},
			{ResourceName: "rawtree_service_account.test", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rawtree_federation_issuer.test", ImportState: true, ImportStateVerify: true},
			{
				ResourceName:      "rawtree_federation_rule.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rule := s.RootModule().Resources["rawtree_federation_rule.test"].Primary
					return rule.Attributes["cluster"] + "/" + rule.ID, nil
				},
			},
		},
	})
}

// TestAccClusterRoutingReadOnly resolves the organization and the existing
// cluster from RAWTREE_CLUSTER, then lists the federation rules of that
// cluster through its regional deployment. It sends only GET requests.
func TestAccClusterRoutingReadOnly(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	accAccessTokenEnv(t)
	ctx := context.Background()
	cluster := os.Getenv("RAWTREE_CLUSTER")
	c := client.New("", os.Getenv("RAWTREE_ACCESS_TOKEN"), firstNonEmpty(os.Getenv("RAWTREE_API_URL"), defaultAPIURL),
		os.Getenv("RAWTREE_ORG"), cluster, "", "")

	orgID, err := c.OrganizationID(ctx)
	if err != nil || orgID == "" {
		t.Fatalf("organization lookup: id %q, error %v", orgID, err)
	}
	dep, err := c.ClusterDeployment(ctx, cluster)
	if err != nil {
		t.Fatalf("cluster lookup: %v", err)
	}
	// A nil deployment is the default deployment.
	t.Logf("cluster %s is on deployment %+v", cluster, dep)

	sdk, route, err := c.ClusterClient(ctx, cluster)
	if err != nil {
		t.Fatalf("regional client for cluster %s: %v", cluster, err)
	}
	lr, err := sdk.FederationRulesListWithResponse(ctx, nil, route)
	if err == nil {
		_, err = client.Result("list federation rules", lr.StatusCode(), lr.Body, lr.JSON200)
	}
	if err != nil {
		t.Fatalf("list of federation rules in cluster %s: %v", cluster, err)
	}
}

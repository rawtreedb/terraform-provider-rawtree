package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// accS3Config uses a bucket and a role that do not exist: the API checks
// neither when it creates or deletes a connector. The API creates the table
// acc_s3_test in RAWTREE_DATABASE on the first run.
func accS3Config(name string) string {
	return fmt.Sprintf(`
data "rawtree_s3_connector_aws_policies" "test" {
  bucket_uri = "s3://rawtree-acc-test-missing/acc/*.ndjson"
}

resource "rawtree_s3_connector" "test" {
  name       = %[1]q
  bucket_uri = data.rawtree_s3_connector_aws_policies.test.bucket_uri
  role_arn   = "arn:aws:iam::000000000000:role/rawtree-acc-test"
  destinations = [{
    database = %[2]q
    table    = "acc_s3_test"
  }]
}
`, name, os.Getenv("RAWTREE_DATABASE"))
}

func TestAccS3Connector(t *testing.T) {
	name := "acc-test-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlpha)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accAccessTokenEnv(t) },
		ProtoV6ProviderFactories: TestAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: accS3Config(name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.rawtree_s3_connector_aws_policies.test", "external_id"),
					resource.TestCheckResourceAttrSet("data.rawtree_s3_connector_aws_policies.test", "trust_policy"),
					resource.TestCheckResourceAttrSet("data.rawtree_s3_connector_aws_policies.test", "required_role_tags.rawtree.com/cluster"),
					resource.TestCheckResourceAttr("rawtree_s3_connector.test", "format", "ndjson"),
					resource.TestCheckResourceAttr("rawtree_s3_connector.test", "status", "active"),
				),
			},
			{
				Config: accS3Config(name + "-renamed"),
				Check:  resource.TestCheckResourceAttr("rawtree_s3_connector.test", "name", name+"-renamed"),
			},
			{
				ResourceName:      "rawtree_s3_connector.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					c := s.RootModule().Resources["rawtree_s3_connector.test"].Primary
					return c.Attributes["cluster"] + "/" + c.ID, nil
				},
			},
		},
	})
}

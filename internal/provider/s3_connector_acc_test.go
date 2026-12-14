package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// accS3Config creates a bucket and a role with the AWS credentials of the
// environment, then the connector. The API checks both when it creates the
// connector. The bucket must be in the AWS region of the cluster deployment.
// The API creates the table acc_s3_test in RAWTREE_DATABASE on the first run.
func accS3Config(suffix, name string) string {
	return fmt.Sprintf(`
provider "aws" {
  region = %[3]q
}

resource "aws_s3_bucket" "test" {
  bucket        = "rawtree-acc-%[1]s"
  force_destroy = true
}

data "rawtree_s3_connector_aws_policies" "test" {
  bucket_uri = "s3://${aws_s3_bucket.test.bucket}/acc/*.ndjson"
}

resource "aws_iam_role" "test" {
  name               = "rawtree-acc-%[1]s"
  assume_role_policy = data.rawtree_s3_connector_aws_policies.test.trust_policy
  tags               = data.rawtree_s3_connector_aws_policies.test.required_role_tags
}

resource "aws_iam_role_policy" "test" {
  role   = aws_iam_role.test.id
  policy = data.rawtree_s3_connector_aws_policies.test.access_policy
}

resource "rawtree_s3_connector" "test" {
  name       = %[2]q
  bucket_uri = data.rawtree_s3_connector_aws_policies.test.bucket_uri
  role_arn   = aws_iam_role.test.arn
  destinations = [{
    database = %[4]q
    table    = "acc_s3_test"
  }]
  depends_on = [aws_iam_role_policy.test]
}
`, suffix, name, firstNonEmpty(os.Getenv("RAWTREE_S3_REGION"), "us-east-1"), os.Getenv("RAWTREE_DATABASE"))
}

func TestAccS3Connector(t *testing.T) {
	suffix := acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)
	name := "acc-test-" + suffix

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { accAccessTokenEnv(t) },
		ProtoV6ProviderFactories: TestAccProtoV6ProviderFactories,
		ExternalProviders:        map[string]resource.ExternalProvider{"aws": {Source: "hashicorp/aws"}},
		Steps: []resource.TestStep{
			{
				Config: accS3Config(suffix, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.rawtree_s3_connector_aws_policies.test", "external_id"),
					resource.TestCheckResourceAttrSet("data.rawtree_s3_connector_aws_policies.test", "required_role_tags.rawtree.com/cluster"),
					resource.TestCheckResourceAttr("rawtree_s3_connector.test", "format", "ndjson"),
					resource.TestCheckResourceAttr("rawtree_s3_connector.test", "status", "active"),
				),
			},
			{
				Config: accS3Config(suffix, name+"-renamed"),
				Check:  resource.TestCheckResourceAttr("rawtree_s3_connector.test", "name", name+"-renamed"),
			},
			{
				Config:            accS3Config(suffix, name+"-renamed"),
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

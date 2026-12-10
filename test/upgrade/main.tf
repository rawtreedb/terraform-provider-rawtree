# Configuration of a user of provider v0.1.0. plan.sh also runs it with
# "database" in place of "project".
terraform {
  required_providers {
    rawtree = {
      source = "rawtreedb/rawtree"
    }
  }
}

provider "rawtree" {
  api_url = "https://example.invalid"
  api_key = "fixture-only"
}

resource "rawtree_waf_ingestion" "logs" {
  project     = "test-project"
  table       = "waf_logs"
  region      = "us-east-1"
  web_acl_arn = "arn:aws:wafv2:us-east-1:000000000000:regional/webacl/test/00000000-0000-0000-0000-000000000000"
}

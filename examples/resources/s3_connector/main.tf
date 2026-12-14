terraform {
  required_providers {
    rawtree = {
      source  = "rawtreedb/rawtree"
      version = "~> 0.6"
    }
    aws = {
      source = "hashicorp/aws"
    }
  }
}

provider "rawtree" {
  # Uses RAWTREE_ACCESS_TOKEN, RAWTREE_ORG and RAWTREE_CLUSTER.
  # API keys (rt_...) cannot manage connectors.
}

locals {
  bucket_uri = "s3://example-logs/app/**/*.ndjson"
}

# The policies, trust and tags that the role needs. The bucket must be in
# the AWS region of the cluster.
data "rawtree_s3_connector_aws_policies" "logs" {
  bucket_uri = local.bucket_uri
}

resource "aws_iam_role" "rawtree" {
  name               = "rawtree-s3-logs"
  assume_role_policy = data.rawtree_s3_connector_aws_policies.logs.trust_policy
  tags               = data.rawtree_s3_connector_aws_policies.logs.required_role_tags
}

resource "aws_iam_role_policy" "rawtree" {
  role   = aws_iam_role.rawtree.id
  policy = data.rawtree_s3_connector_aws_policies.logs.access_policy
}

# Load new files from the bucket into default.logs.
resource "rawtree_s3_connector" "logs" {
  name       = "logs"
  bucket_uri = local.bucket_uri
  role_arn   = aws_iam_role.rawtree.arn

  destinations = [{
    database = "default"
    table    = "logs"
  }]

  depends_on = [aws_iam_role_policy.rawtree]
}

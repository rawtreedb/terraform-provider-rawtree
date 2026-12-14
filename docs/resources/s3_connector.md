---
page_title: "rawtree_s3_connector Resource - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Manages a Tinybird RawTree connector that loads new files from an Amazon S3 bucket into a RawTree table.
---

# rawtree_s3_connector (Resource)

Manages an S3 connector in a cluster. The connector reads the new files that match a key pattern in an S3 bucket and writes them into one Tinybird RawTree table (the destination).

RawTree reads the bucket with an IAM role in your AWS account. The connector has no secrets: RawTree assumes the role with the external ID of your organization. Use the data source [`rawtree_s3_connector_aws_policies`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/data-sources/s3_connector_aws_policies) to get the trust policy, the access policy and the tags of the role. The bucket must be in the AWS region of the cluster deployment.

When it creates the connector, the API assumes the role and reads the bucket. The bucket must belong to the AWS account of the role. A new role can need some seconds before AWS accepts it, so the provider tries the create again for up to 2 minutes when the API reports an IAM error.

A delete stops the imports of the connector first, and the provider waits for up to 10 minutes until the API deletes the connector. Data that the connector imported stays in the table.

Only `name` and `status` can change in place. Terraform refuses a plan that changes the settings or the destination: such a change needs a new connector. To make the change, destroy the connector and create it again.

Requires the provider `access_token` and `organization`. API keys (`rt_...`) cannot manage connectors.

~> **Interactive use only.** This resource needs a user access token, which expires after 15 minutes and which the provider cannot refresh. Run `terraform apply` from a workstation with a new token. API keys and workload federation tokens do not work, so this resource cannot run unattended in CI.

~> **Availability.** S3 connectors are not enabled in all environments. In an environment without them, the API returns "S3 connectors are not enabled in this environment".

## Example Usage

```hcl
locals {
  bucket_uri = "s3://example-logs/app/**/*.ndjson"
}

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
```

## Schema

### Required

- `name` (String) - Connector name. Can be changed in place.
- `bucket_uri` (String) - `s3://bucket/key-pattern`. In the pattern, `*` and `?` match in one path segment, `**` matches across segments, and `**/` matches zero or more directories. Cannot change after creation.
- `role_arn` (String) - ARN of the IAM role that RawTree assumes to read the bucket. Cannot change after creation.
- `destinations` (List of Object) - The table that the connector writes to: exactly one. Cannot change after creation.
  - `database` (String, Required) - Destination database.
  - `table` (String, Required) - Destination table.
  - `id` (String, Read-Only) - Destination ID.

### Optional

- `cluster` (String) - Cluster name or ID. Defaults to the provider `cluster`. Changing it forces a new resource, so prefer the ID (`rawtree_cluster.x.id`): a cluster name can change.
- `format` (String) - `ndjson`, `csv` or `parquet`. When not set, the API uses the extension of the key pattern (`.ndjson`, `.jsonl`, `.csv` or `.parquet`), and the state holds that value. Cannot change after creation.
- `from_time` (String) - RFC 3339 time. The connector ignores the objects that changed before this time. Cannot change after creation.
- `status` (String) - `active` or `paused`. Can be changed in place.
- `credentials_wo_version` (Number) - Not used: S3 connectors have no credentials.

### Read-Only

- `id` (String) - Connector ID.
- `credentials_configured` (Boolean) - Always false for an S3 connector.
- `revision` (Number) - Connector revision.
- `created_at` (String) - Creation timestamp.
- `updated_at` (String) - Last update timestamp.

## Import

Import with `<cluster>/<connector_id>`:

```shell
terraform import rawtree_s3_connector.example analytics/7c9e6679-0000-4000-8000-000000000001
```

The import fails if the connector has a different type.

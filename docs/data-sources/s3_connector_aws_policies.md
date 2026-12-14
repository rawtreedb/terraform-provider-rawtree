---
page_title: "rawtree_s3_connector_aws_policies Data Source - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  IAM documents for the role that a rawtree_s3_connector assumes.
---

# rawtree_s3_connector_aws_policies (Data Source)

Gives the IAM documents for the role that a [`rawtree_s3_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/s3_connector) assumes. The API needs only the bucket URI, so you can create the role before the connector. See the example of the resource.

The role must have all the `required_role_tags`, or RawTree cannot assume it. The tag `rawtree.com/cluster` names the cluster whose RawTree servers can assume the role.

Requires the provider `access_token`. Interactive use only, as for the connector resources.

## Example Usage

```hcl
data "rawtree_s3_connector_aws_policies" "logs" {
  bucket_uri = "s3://example-logs/app/**/*.ndjson"
}

resource "aws_iam_role" "rawtree" {
  name               = "rawtree-s3-logs"
  assume_role_policy = data.rawtree_s3_connector_aws_policies.logs.trust_policy
  tags               = data.rawtree_s3_connector_aws_policies.logs.required_role_tags
}
```

## Schema

### Required

- `bucket_uri` (String) - `s3://bucket/key-pattern`, the same value as in the connector.

### Optional

- `cluster` (String) - Cluster name or ID. Defaults to the provider `cluster`.

### Read-Only

- `access_policy` (String) - JSON policy to attach to the role: read access to the bucket and management of its notifications.
- `trust_policy` (String) - JSON trust policy of the role.
- `required_role_tags` (Map of String) - Tags that the role must have.
- `cluster_role_arn` (String) - IAM role of the cluster. Its RawTree server assumes the role to read files.
- `backend_role_arn` (String) - IAM role of the RawTree backend. It assumes the role to manage the bucket notifications.
- `external_id` (String) - External ID of the organization. It is the same for all S3 connectors of the organization.

# Changelog

## Unreleased

- **Breaking change.** `rawtree_cluster` no longer accepts `deletion_protection` or blocks deletion by default. Remove the argument before upgrading. To block deletion and replacement while the resource remains in configuration, use Terraform's [`prevent_destroy`](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#prevent_destroy). Review the plan before applying.
- `rawtree_cluster` now rejects changes to sizing, region and storage settings. Only `name` and `idle_timeout_minutes` can change in place. If a readiness check fails after creation, the provider keeps the cluster ID and warns when the status is uncertain.

- `rawtree_service_account` now changes `role` in place. A change of `name` or `description` still replaces the service account.
- Internal: update of the RawTree Go SDK to v0.5.0. `rawtree_table` sends the database in the request body.

## 0.6.1 (2026-12-14)

- Docs: `rawtree_kafka_connector`, `rawtree_nats_connector` and `rawtree_postgres_connector` are marked as not supported. RawTree does not yet support these connectors for customers. The main page and the README list the supported sources.
- Docs: corrections on the main page and on the pages of `rawtree_database`, `rawtree_federation_rule` and the three AWS ingestion resources. The lists of AWS permissions were not complete.

## 0.6.0 (2026-12-14)

- New resource `rawtree_s3_connector`: loads new files from an Amazon S3 bucket into a table.
- New data source `rawtree_s3_connector_aws_policies`: the IAM trust policy, access policy and tags that the S3 connector role needs.
- New data source `rawtree_query`: runs a read-only SQL query and returns the rows.
- The pages of the AWS ingestion resources list the AWS permissions that they need.

## 0.5.1 (2026-12-11)

- Internal: update of the RawTree Go SDK.

## 0.5.0 (2026-12-11)

- **Changed behavior:** only `name` and `status` of a connector can change in place. The plan refuses a change to the settings, the destinations or the credentials. To make such a change, destroy the connector and create it again.
- A plan no longer shows `(known after apply)` for the computed values of connectors and clusters when an update does not change them.
- New guide: [Start with the provider](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/guides/getting-started).

## 0.4.0 (2026-12-10)

- `terraform query` finds the databases and workflows of a cluster and writes their `resource` and `import` blocks. It needs Terraform 1.14 or later.

## 0.3.0 (2026-12-10)

- New resources: `rawtree_database`, `rawtree_table`, `rawtree_api_key`, `rawtree_workflow`, `rawtree_cluster`, `rawtree_kafka_connector`, `rawtree_nats_connector`, `rawtree_postgres_connector`, `rawtree_service_account`, `rawtree_federation_issuer` and `rawtree_federation_rule`.
- New provider argument `access_token` for clusters, connectors, service accounts and federation.
- **Breaking:** `rawtree_s3_ingestion` is removed. From 0.6.0, use `rawtree_s3_connector`.
- **Breaking:** RawTree no longer has projects. Remove `project` and `organization` from the ingestion resources. See [Upgrade from 0.1](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs#upgrade-from-01).

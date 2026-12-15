---
page_title: "rawtree_cluster Resource - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Manages a dedicated Tinybird RawTree cluster in the provider organization.
---

# rawtree_cluster (Resource)

Manages a dedicated cluster in the provider organization. The create request goes to the deployment of the chosen region, and Terraform then waits until the cluster reports ready (up to 30 minutes). If Terraform loses access to the status endpoint or the wait times out, it keeps the cluster ID and warns that readiness is unconfirmed. Verify the cluster is ready before using it. Renew expired credentials and run `terraform plan` to refresh its status. A confirmed `error` phase fails the apply.

~> **Breaking change for upgrades from v0.6.1 and earlier.** Remove `deletion_protection` from your configuration. The provider no longer blocks deletion by default. To block planned deletion and replacement, add the Terraform `lifecycle` rule shown below. Review `terraform plan` before applying, especially if a previous create failed.

The RawTree API lets you change `name` and `idle_timeout_minutes` on an existing cluster. If you change the region, replica count, sizes, S3 storage settings, `external_id` or `resource_tag`, `terraform plan` reports an error. If Terraform learns a value only during apply, the provider checks it then, before updating the cluster. For example, changing `replicas` from 2 to 3 leaves the original cluster untouched. To use different settings, define a separate cluster and migrate your data.

The cluster pauses automatically after `idle_timeout_minutes` of inactivity. This resource does not manage manual stops or resumes.

Requires the provider `access_token` and `organization`. API keys (`rt_...`) cannot manage clusters.

~> **Interactive use only.** This resource needs a user access token, which expires after 15 minutes and which the provider cannot refresh. Run `terraform apply` from a workstation with a new token. API keys and workload federation tokens do not work, so this resource cannot run unattended in CI.

## Example Usage

```hcl
resource "rawtree_cluster" "analytics" {
  name                 = "analytics"
  region_id            = "6f1c1f7e-0000-4000-8000-000000000001" # rtree cluster regions
  replicas             = 2
  min_size             = "2:8"  # rtree cluster sizes
  max_size             = "8:32"
  idle_timeout_minutes = 0
}
```

### Optional protection against deletion

To make Terraform reject plans that delete or replace the cluster, add this block inside `resource "rawtree_cluster" "analytics"`.

```hcl
lifecycle {
  prevent_destroy = true
}
```

[Terraform only enforces this rule while the resource block is present](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#prevent_destroy). Removing the entire block also removes the rule and can delete the cluster on the next apply. The rule has no effect on other RawTree clients. Deletion destroys the cluster data. RawTree removes the infrastructure asynchronously.

### Customer-owned S3 storage

```hcl
resource "rawtree_cluster" "byo_s3" {
  name      = "byo-s3"
  region_id = "6f1c1f7e-0000-4000-8000-000000000001"
  replicas  = 2
  min_size  = "4:16"

  s3_storage = {
    data_bucket    = "acme-rawtree-data"
    backups_bucket = "acme-rawtree-backups"
    role_arn       = "arn:aws:iam::123456789012:role/rawtree-storage"
  }
  external_id = "acme-rawtree"
}
```

## Schema

### Required

- `name` (String) - Cluster name. Can be changed in place.
- `region_id` (String) - Region ID from `rtree cluster regions`. You can also use a unique region name or cloud region. If the name matches multiple regions, the error lists their IDs. You can switch identifiers for the same region. The region itself is fixed at creation.
- `replicas` (Number) - Number of replicas. Fixed at creation.
- `min_size` (String) - Initial and minimum size per replica as `CPU_CORES:MEMORY_GIB`, for example `2:8`. Run `rtree cluster sizes` or call `GET /v1/clusters/sizes` to see valid sizes. The API rejects other values at apply time. Fixed at creation.

### Optional

- `max_size` (String) - Maximum autoscaling size per replica as `CPU_CORES:MEMORY_GIB`. Defaults to `min_size`. Fixed at creation.
- `idle_timeout_minutes` (Number) - Minutes without activity before the cluster pauses: `0` disables idling, else 15 to 43200 (30 days). Defaults to the API default. Can be changed in place.
- `s3_storage` (Object) - Customer-owned S3 storage. Omit for RawTree-managed storage. Requires `external_id`. Fixed at creation.
  - `data_bucket` (String, Required) - Bucket for cluster data.
  - `data_path` (String) - Path prefix in the data bucket. Default `""`.
  - `backups_bucket` (String, Required) - Bucket for backups.
  - `backups_path` (String) - Path prefix in the backups bucket. Default `""`.
  - `role_arn` (String, Required) - IAM role that RawTree assumes to reach the buckets. The API does not return it, so it is not checked for drift. Set it on the first apply after import. It cannot change once set.
- `external_id` (String) - External ID RawTree sends when it assumes `role_arn`. Required with `s3_storage`, else generated when omitted. Fixed at creation.
- `resource_tag` (String) - Value of the `rawtree.com/cluster` AWS resource tag. Generated when omitted. Fixed at creation.

### Read-Only

- `id` (String) - Cluster ID.
- `status` (String) - Lifecycle phase, for example `ready`, `stopped` or `provisioning`.
- `deployment_id` (String) - Regional deployment that serves the cluster.
- `cloud_region` (String) - Cloud region of that deployment.
- `rawtree_version` (String) - RawTree version the cluster runs.
- `created_at` (String) - Creation timestamp.

## Drift

`name`, `idle_timeout_minutes`, `external_id`, `resource_tag` and the S3 buckets and paths are refreshed from the API. `replicas`, `min_size` and `max_size` are read only on import because a stopped or autoscaling cluster can report different resources.

## Recover a failed cluster

If RawTree reports a provisioning error, Terraform marks the cluster as tainted and can replace it on the next apply. Older provider versions could also mark a healthy cluster as tainted after a failed status check.

1. Run `terraform state show rawtree_cluster.analytics` and verify the cluster ID and status in RawTree. Use your own resource address throughout.
2. If the cluster is healthy and Terraform marked it as tainted, run `terraform untaint rawtree_cluster.analytics`. This clears the replacement request. It does not repair the cluster.
3. Review `terraform plan`. If it proposes a replacement, stop unless you intend to delete the cluster and its data.

## Import

Import with the cluster ID:

```shell
terraform import rawtree_cluster.analytics 8b6f0c1e-0000-4000-8000-000000000001
```

`region_id`, `replicas` and the sizes are filled from the API. `s3_storage.role_arn` is not returned by the API, so set it in the configuration. The first apply stores it in state.

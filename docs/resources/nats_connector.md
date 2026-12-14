---
page_title: "rawtree_nats_connector Resource - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Manages a Tinybird RawTree connector that streams NATS JetStream streams into RawTree tables.
---

# rawtree_nats_connector (Resource)

~> **Not supported at this time.** RawTree does not yet support NATS connectors for customers. Do not use this resource for production data. The supported connector is [`rawtree_s3_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/s3_connector).

Manages a NATS connector in a cluster. The connector reads NATS JetStream streams and writes each stream into a Tinybird RawTree table (a destination).

Secrets go in write-only attributes (`_wo`). Terraform never stores them in state or plan files. The API reads them only when it creates the connector.

Only `name` and `status` can change in place. Terraform refuses a plan that changes the settings, the destinations or `credentials_wo_version`: such a change needs a new connector. A new connector does not keep the read position of the source and does not load older data again. To make the change, destroy the connector and create it again. Write-only attributes need Terraform 1.11 or later.

Each optional setting without a value uses the API default, and the provider does not report that default as a change.

Requires the provider `access_token` and `organization`. API keys (`rt_...`) cannot manage connectors.

~> **Interactive use only.** This resource needs a user access token, which expires after 15 minutes and which the provider cannot refresh. Run `terraform apply` from a workstation with a new token. API keys and workload federation tokens do not work, so this resource cannot run unattended in CI.

## Example Usage

```hcl
resource "rawtree_nats_connector" "events" {
  name    = "events"
  servers = "tls://nats.example.com:4222"

  auth = {
    user        = "rawtree"
    password_wo = var.nats_password
  }
  credentials_wo_version = 1

  destinations = [{
    database = "default"
    table    = "events"
    stream   = "EVENTS"
    consumer = "rawtree"
  }]
}
```

## Schema

### Required

- `name` (String) - Connector name. Can be changed in place.
- `servers` (String) - NATS servers as a comma-separated list of `nats://` or `tls://` URLs, 1 to 32.
- `destinations` (List of Object) - Destination tables. Cannot change after creation.
  - `database` (String, Required) - Destination database.
  - `table` (String, Required) - Destination table.
  - `stream` (String, Required) - NATS stream to read.
  - `consumer` (String, Required) - Durable NATS consumer name.
  - `id` (String, Read-Only) - Destination ID.

### Optional

- `cluster` (String) - Cluster name or ID. Defaults to the provider `cluster`. Changing it forces a new resource, so prefer the ID (`rawtree_cluster.x.id`): a cluster name can change.
- `auth` (Object) - Authentication with one of three methods. Omit the block for a server without authentication. The provider refuses attributes of two methods in one block.
  - `user` (String) - User name, for the user and password method.
  - `password_wo` (String, Sensitive, Write-only) - Password of the user.
  - `token_wo` (String, Sensitive, Write-only) - Token, for the token method.
  - `nkey` (String) - Public NKey, for the NKey method.
  - `seed_wo` (String, Sensitive, Write-only) - Seed of the NKey.
- `tls` (Object) - TLS settings. TLS verifies the server certificate and hostname.
  - `enabled` (Boolean, Required) - Whether the connection uses TLS.
- `batch` (Object) - Batch settings.
  - `max_events` (Number) - Maximum number of events in a batch, 1 to 100000.
  - `timeout_secs` (Number) - Maximum age of a batch in seconds, more than 0 and at most 60.
- `credentials_wo_version` (Number) - Version of the write-only attributes. Cannot change after creation.
- `status` (String) - `active` or `paused`. Can be changed in place.

### Read-Only

- `id` (String) - Connector ID.
- `credentials_configured` (Boolean) - Whether the API holds credentials for the connector.
- `revision` (Number) - Connector revision.
- `created_at` (String) - Creation timestamp.
- `updated_at` (String) - Last update timestamp.

## Import

Import with `<cluster>/<connector_id>`:

```shell
terraform import rawtree_nats_connector.example analytics/7c9e6679-0000-4000-8000-000000000001
```

The import fails if the connector has a different type. After import, the state holds every setting that the API returns. The first apply sends your configured settings and secrets once.

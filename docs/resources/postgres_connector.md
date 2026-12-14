---
page_title: "rawtree_postgres_connector Resource - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Manages a Tinybird RawTree connector that streams changes of a PostgreSQL publication into RawTree tables.
---

# rawtree_postgres_connector (Resource)

~> **Not supported at this time.** RawTree does not yet support PostgreSQL connectors for customers. Do not use this resource for production data. The supported connector is [`rawtree_s3_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/s3_connector).

Manages a PostgreSQL connector in a cluster. The connector reads a publication through logical replication and writes each set of source tables into a Tinybird RawTree table (a destination).

Secrets go in write-only attributes (`_wo`). Terraform never stores them in state or plan files. The API reads them only when it creates the connector.

Only `name` and `status` can change in place. Terraform refuses a plan that changes the settings, the destinations or `credentials_wo_version`: such a change needs a new connector. A new connector does not keep the read position of the source and does not load older data again. To make the change, destroy the connector and create it again. Write-only attributes need Terraform 1.11 or later.

Each optional setting without a value uses the API default, and the provider does not report that default as a change.

Requires the provider `access_token` and `organization`. API keys (`rt_...`) cannot manage connectors.

~> **Interactive use only.** This resource needs a user access token, which expires after 15 minutes and which the provider cannot refresh. Run `terraform apply` from a workstation with a new token. API keys and workload federation tokens do not work, so this resource cannot run unattended in CI.

## Example Usage

```hcl
resource "rawtree_postgres_connector" "orders" {
  name = "orders-cdc"

  host        = "db.example.com"
  database    = "shop"
  user        = "rawtree"
  publication = "rawtree_pub"
  slot        = "rawtree_slot"

  password_wo            = var.pg_password
  credentials_wo_version = 1

  destinations = [{
    database = "shop"
    table    = "orders"
    tables   = ["public.orders"]
  }]
}
```

## Schema

### Required

- `name` (String) - Connector name. Can be changed in place.
- `host` (String) - Hostname or IP address of the PostgreSQL server.
- `database` (String) - Source database.
- `user` (String) - User with the replication privilege.
- `publication` (String) - Publication to read. It must exist: the connector does not create it.
- `slot` (String) - Replication slot name: lowercase letters, digits and underscores.
- `destinations` (List of Object) - Destination tables. Cannot change after creation.
  - `database` (String, Required) - Destination database.
  - `table` (String, Required) - Destination table.
  - `tables` (List of String, Required) - Source tables as `schema.table`.
  - `initial_load` (Boolean) - Copy the existing rows before streaming changes. Defaults to `true`. Only possible for destinations created together with the connector.
  - `id` (String, Read-Only) - Destination ID.

### Optional

- `cluster` (String) - Cluster name or ID. Defaults to the provider `cluster`. Changing it forces a new resource, so prefer the ID (`rawtree_cluster.x.id`): a cluster name can change.
- `port` (Number) - Port of the PostgreSQL server. The API default is `5432`.
- `password_wo` (String, Sensitive, Write-only) - Password of the user.
- `create_slot_if_missing` (Boolean) - Create the slot on the first run if it does not exist. The API default is `true`, and the API also sets `true` when a destination asks for an initial load.
- `tls` (Object) - TLS settings.
  - `ca_certificate` (String, Required) - PEM certificate bundle. When set, it is the only trusted certificate authority.
- `batch` (Object) - Batch settings.
  - `max_events` (Number) - Maximum number of events in a batch, 1 to 100000.
  - `timeout_secs` (Number) - Maximum age of a batch in seconds, more than 0 and at most 60.
- `credentials_wo_version` (Number) - Version of the write-only attributes. Cannot change after creation.
- `status` (String) - `active` or `paused`. Can be changed in place.

### Read-Only

- `id` (String) - Connector ID.
- `credentials_configured` (Boolean) - Whether the API holds credentials for the connector.
- `slot_owned` (Boolean) - Whether RawTree created the replication slot and drops it when the connector is deleted.
- `revision` (Number) - Connector revision.
- `created_at` (String) - Creation timestamp.
- `updated_at` (String) - Last update timestamp.

## Import

Import with `<cluster>/<connector_id>`:

```shell
terraform import rawtree_postgres_connector.example analytics/7c9e6679-0000-4000-8000-000000000001
```

The import fails if the connector has a different type. After import, the state holds every setting that the API returns. The first apply sends your configured settings and secrets once.

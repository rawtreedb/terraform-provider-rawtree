---
page_title: "rawtree_kafka_connector Resource - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Manages a Tinybird RawTree connector that streams Kafka topics into RawTree tables.
---

# rawtree_kafka_connector (Resource)

~> **Not supported at this time.** RawTree does not yet support Kafka connectors for customers. Do not use this resource for production data. The supported connector is [`rawtree_s3_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/s3_connector).

Manages a Kafka connector in a cluster. The connector reads Kafka topics and writes each set of topics into a Tinybird RawTree table (a destination).

Secrets go in write-only attributes (`_wo`). Terraform never stores them in state or plan files. The API reads them only when it creates the connector.

Only `name` and `status` can change in place. Terraform refuses a plan that changes the settings, the destinations or `credentials_wo_version`: such a change needs a new connector. A new connector does not keep the read position of the source and does not load older data again. To make the change, destroy the connector and create it again. Write-only attributes need Terraform 1.11 or later.

Each optional setting without a value uses the API default, and the provider does not report that default as a change.

Requires the provider `access_token` and `organization`. API keys (`rt_...`) cannot manage connectors.

~> **Interactive use only.** This resource needs a user access token, which expires after 15 minutes and which the provider cannot refresh. Run `terraform apply` from a workstation with a new token. API keys and workload federation tokens do not work, so this resource cannot run unattended in CI.

## Example Usage

```hcl
resource "rawtree_kafka_connector" "events" {
  cluster = "analytics"
  name    = "events"

  bootstrap_servers = "broker-1:9092,broker-2:9092"

  tls = { enabled = true }
  sasl = {
    mechanism   = "SCRAM-SHA-512"
    username    = "rawtree"
    password_wo = var.kafka_password
  }
  credentials_wo_version = 1

  destinations = [{
    database = "default"
    table    = "events"
    topics   = ["events"]
  }]
}
```

## Schema

### Required

- `name` (String) - Connector name. Can be changed in place.
- `bootstrap_servers` (String) - Kafka brokers as a comma-separated list of `host:port`.
- `destinations` (List of Object) - Destination tables. Cannot change after creation.
  - `database` (String, Required) - Destination database.
  - `table` (String, Required) - Destination table.
  - `topics` (List of String, Required) - Kafka topics to read, 1 to 100.
  - `group_id` (String) - Kafka consumer group. Generated when omitted.
  - `id` (String, Read-Only) - Destination ID.

### Optional

- `cluster` (String) - Cluster name or ID. Defaults to the provider `cluster`. Changing it forces a new resource, so prefer the ID (`rawtree_cluster.x.id`): a cluster name can change.
- `auto_offset_reset` (String) - Where a new consumer group starts: `largest` or `smallest`. The API default is `largest`.
- `tls` (Object) - TLS settings. Omit the block for a connection without TLS.
  - `enabled` (Boolean, Required) - Whether the connection uses TLS.
  - `verify_certificate` (Boolean) - Whether to verify the broker certificate. The API default is `true`.
  - `verify_hostname` (Boolean) - Whether to verify the broker hostname. The API default is `true`.
  - `ca_certificate` (String) - PEM certificate bundle of the certificate authority.
  - `client_certificate` (String) - PEM client certificate, for mutual TLS.
  - `client_key_wo` (String, Sensitive, Write-only) - PEM private key of the client certificate.
- `sasl` (Object) - SASL authentication. Omit the block for a connection without SASL.
  - `mechanism` (String, Required) - `PLAIN`, `SCRAM-SHA-256` or `SCRAM-SHA-512`.
  - `username` (String, Required, Sensitive) - SASL username. The API does not return it, so the provider does not detect a change made outside Terraform.
  - `password_wo` (String, Sensitive, Write-only) - SASL password.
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
terraform import rawtree_kafka_connector.example analytics/7c9e6679-0000-4000-8000-000000000001
```

The import fails if the connector has a different type. After import, the state holds every setting that the API returns. The API does not return the SASL username, so that value comes from your configuration. The first apply sends your configured settings and secrets once.

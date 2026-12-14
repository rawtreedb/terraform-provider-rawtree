# Terraform Provider for Tinybird RawTree

Manage [Tinybird RawTree](https://rawtree.com) with Terraform: create databases and tables, and build the pipelines that ingest your data.

## Quick start

This guide takes you from an empty directory to rows in a RawTree table.

**Before you start**

- [Terraform](https://developer.hashicorp.com/terraform/downloads) 1.0 or later
- A RawTree account. The console creates your first cluster when you sign up.
- An API key (`rt_...`) that can create databases. To get one, open **API keys** in the RawTree console.

### 1. Configure the provider

Put this in a file `main.tf`:

```hcl
terraform {
  required_providers {
    rawtree = {
      source  = "rawtreedb/rawtree"
      version = "~> 0.6"
    }
  }
}

provider "rawtree" {}
```

Give the API key to the provider through the environment, so that it stays out of your files:

```sh
export RAWTREE_API_KEY=rt_...
```

### 2. Create a database and a table

Add this to `main.tf`:

```hcl
resource "rawtree_database" "analytics" {
  name = "analytics"
}

resource "rawtree_table" "events" {
  database = rawtree_database.analytics.name
  name     = "events"
}
```

Then create them:

```sh
terraform init
terraform apply
```

You do not declare columns. The table creates them from the data that it receives.

### 3. Send the first rows

```sh
curl -X POST "https://api.rawtree.com/v1/tables/events?database=analytics" \
  -H "Authorization: Bearer $RAWTREE_API_KEY" \
  -H "Content-Type: application/json" \
  -d '[{"action":"signup","user_id":1},{"action":"login","user_id":1}]'
```

### 4. Query the rows

```sh
curl -G "https://api.rawtree.com/v1/query" \
  -H "Authorization: Bearer $RAWTREE_API_KEY" \
  --data-urlencode "database=analytics" \
  --data-urlencode "sql=SELECT action, count() AS events FROM events GROUP BY action"
```

The response has one row for each action. Your data is in RawTree.

To use a query result in Terraform, see the [`rawtree_query`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/data-sources/query) data source.

### Clean up

`terraform destroy` removes the table and the database, with the rows.

## Next: ingest from your sources

Each resource creates the full pipeline into a RawTree table.

| Source | Resource |
|--------|----------|
| AWS WAF logs | [`rawtree_waf_ingestion`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/waf_ingestion) |
| CloudFront access logs | [`rawtree_cloudfront_ingestion`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/cloudfront_ingestion) |
| Supabase Postgres (CDC) | [`rawtree_supabase_cdc_ingestion`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/supabase_cdc_ingestion) |
| Kafka | [`rawtree_kafka_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/kafka_connector) |
| NATS | [`rawtree_nats_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/nats_connector) |
| PostgreSQL | [`rawtree_postgres_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/postgres_connector) |
| Files in Amazon S3 | [`rawtree_s3_connector`](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/resources/s3_connector) |

For example, AWS WAF logs:

```hcl
resource "rawtree_waf_ingestion" "waf_logs" {
  table       = "waf_logs"
  web_acl_arn = "arn:aws:wafv2:us-east-1:123456789012:global/webacl/my-web-acl/abc123"
  region      = "us-east-1"
}
```

The WAF, CloudFront and Supabase resources also need AWS credentials. The S3 connector needs an IAM role in your AWS account. Each page lists the permissions. The connectors need a user access token and not an API key, so run them from a workstation and not in CI.

## Usage

For examples of each resource, see the [examples](examples/) directory.

For the arguments and the behavior of each resource, see the [documentation in the Terraform Registry](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs).

- [Start with an existing cluster, or create one](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs/guides/getting-started): import what you have with `terraform query`
- [Upgrade from 0.1](https://registry.terraform.io/providers/rawtreedb/rawtree/latest/docs#upgrade-from-01)
- [Build and test the provider](CONTRIBUTING.md)

## License

[Mozilla Public License v2.0](LICENSE)

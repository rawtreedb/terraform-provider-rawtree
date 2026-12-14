---
page_title: "rawtree_query Data Source - Tinybird RawTree"
subcategory: "Tinybird RawTree"
description: |-
  Runs a read-only SQL query and returns its rows.
---

# rawtree_query (Data Source)

Runs a read-only SQL query on a Tinybird RawTree cluster and returns its rows. Use it to put a value from your data into the configuration of another resource, or into an output. It uses the provider `api_key`.

Terraform runs the query in each plan. The API refuses a query that changes data: it accepts `SELECT`, `WITH`, `EXPLAIN` and `DESCRIBE`.

~> Terraform saves the rows in the state in plain text. Do not select data that must stay secret.

A result of more than 1000 rows is an error. Add a `LIMIT` or an aggregation to the query.

## Example Usage

```hcl
# Count the error events of the last day.
data "rawtree_query" "errors" {
  database = "analytics"
  sql      = "SELECT level, count() AS events FROM logs WHERE ts > now() - INTERVAL 1 DAY GROUP BY level ORDER BY level"
}

# Each value is a string. Convert a number with tonumber().
output "events_by_level" {
  value = { for row in data.rawtree_query.errors.rows : row.level => tonumber(row.events) }
}
```

## Schema

### Required

- `sql` (String) - The query.

### Optional

- `database` (String) - The database the SQL runs in. Defaults to the provider database, else to the database of the API key.

### Read-Only

- `rows` (List of Map of String) - The rows, each a map from column name to value. A string value is the string itself and a NULL is `null`. Each other value is its JSON text: `3`, `true`, `["a","b"]`. RawTree returns 64-bit integers as strings.

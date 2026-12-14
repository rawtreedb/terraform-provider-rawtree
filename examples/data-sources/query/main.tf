# Count the error events of the last day.
data "rawtree_query" "errors" {
  database = "analytics"
  sql      = "SELECT level, count() AS events FROM logs WHERE ts > now() - INTERVAL 1 DAY GROUP BY level ORDER BY level"
}

# Each value is a string. Convert a number with tonumber().
output "events_by_level" {
  value = { for row in data.rawtree_query.errors.rows : row.level => tonumber(row.events) }
}

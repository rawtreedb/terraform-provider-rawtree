terraform {
  required_providers {
    rawtree = {
      source  = "rawtreedb/rawtree"
      version = "~> 0.1"
    }
  }
}

provider "rawtree" {
  # Uses RAWTREE_ACCESS_TOKEN, RAWTREE_ORG and RAWTREE_CLUSTER.
  # API keys (rt_...) cannot manage connectors.
}

variable "pg_password" {
  type      = string
  sensitive = true
}

# Stream changes of public.orders into shop.orders. The password is
# write-only: change credentials_wo_version to send a new one.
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

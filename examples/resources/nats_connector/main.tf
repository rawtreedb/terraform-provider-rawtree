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

variable "nats_password" {
  type      = string
  sensitive = true
}

# Read the stream EVENTS into default.events. The password is
# write-only: change credentials_wo_version to send a new one.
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

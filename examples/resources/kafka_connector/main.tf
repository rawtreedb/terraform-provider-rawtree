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

variable "kafka_password" {
  type      = string
  sensitive = true
}

# Read the topic events into default.events. The password is
# write-only: change credentials_wo_version to send a new one.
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

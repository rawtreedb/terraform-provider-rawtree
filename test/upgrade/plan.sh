#!/usr/bin/env bash
# Plans a WAF ingestion from a v0.1.0 state with this build of the provider.
# The plan must update the resource in place, with project and with database.
# It does not refresh, so it needs no AWS or RawTree account.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/config"
go -C "$root" build -o "$work/bin/terraform-provider-rawtree" .
cat > "$work/terraform.rc" <<CONFIG
provider_installation {
  dev_overrides { "rawtreedb/rawtree" = "$work/bin" }
  direct {}
}
CONFIG
export TF_CLI_CONFIG_FILE="$work/terraform.rc"
for attribute in project database; do
  cp "$root/test/upgrade/waf-v0.1.0.json" "$work/config/terraform.tfstate"
  sed "s/^  project /  $attribute /" "$root/test/upgrade/main.tf" > "$work/config/main.tf"
  terraform -chdir="$work/config" plan -input=false -refresh=false -out="$work/upgrade.plan" > /dev/null
  terraform -chdir="$work/config" show -json "$work/upgrade.plan" | python3 -c '
import json, sys
(resource,) = json.load(sys.stdin)["resource_changes"]
change = resource["change"]
assert change["actions"] == ["update"], change["actions"]
before, after = change["before"], change["after"]
assert after["id"] == before["id"]
assert after["database"] == "test-project", after["database"]
assert after["endpoint_url"] == "https://example.invalid/v1/tables/waf_logs?database=test-project&transform=firehose", after["endpoint_url"]
'
  echo "ok: v0.1.0 state with $attribute updates in place"
done

#!/usr/bin/env bash
# Build an isolated preview and validate the AWS + Trustgrid configuration.
set -euo pipefail
cd "$(dirname "$0")/../.."
qa=$(mktemp -d)
echo "Terraform test directory: $qa"
platform="$(go env GOOS)_$(go env GOARCH)"
plugins="$qa/mirror/registry.terraform.io/trustgrid/tg/0.0.287/$platform"
mkdir -p "$plugins"
go build -o "$plugins/terraform-provider-tg_v0.0.287" .
cp examples/tgw-connect/*.tf examples/tgw-connect/terraform.tfvars.example "$qa/"
export TF_DATA_DIR="$qa/.terraform"
export TF_CLI_CONFIG_FILE="$qa/terraform.rc"
cat > "$TF_CLI_CONFIG_FILE" <<EOF
provider_installation {
  filesystem_mirror {
    path    = "$qa/mirror"
    include = ["registry.terraform.io/trustgrid/tg"]
  }
  direct {
    include = ["registry.terraform.io/hashicorp/aws"]
  }
}
EOF
if [[ -n "${1:-}" ]]; then
  terraform -chdir="$qa" init -backend=false -plugin-dir="$qa/mirror" -plugin-dir="$1" -no-color
else
  terraform -chdir="$qa" init -backend=false -no-color
fi
terraform -chdir="$qa" validate -no-color
terraform -chdir="$qa" providers schema -json | jq -e '
  .provider_schemas["registry.terraform.io/trustgrid/tg"].resource_schemas
  | has("tg_bgp_export_policy") and (.tg_network_config.block.attributes | has("managed_gre"))'

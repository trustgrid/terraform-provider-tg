# AWS Transit Gateway Connect with two Trustgrid gateways

This example starts with an existing Transit Gateway (TGW), VPC transport attachment, application attachments, gateway cluster and virtual network. It builds the Connect attachment and peers, routes, member GRE tunnels, shared VPN interface, identity NAT rules and BGP sessions. The transport must route the TGW CIDR through each member's LAN with the specified source IP. Configure application routes, security groups and Trustgrid access rules for the test traffic.

## Build and validate the preview

From the provider repository root, use Go 1.26, Terraform 1.9 or newer, Bash and jq. The script builds Trustgrid provider version 0.0.287 into a new temporary filesystem mirror. It copies the example into a fresh directory, initializes Terraform, validates the configuration and checks the provider schema. It prints the directory on the first line. Each run gets a separate lock file and local state.

```bash
env -u TF_ACC go test ./...
TF_ACC=1 go test -count=1 -v ./acctests -run '^(TestAccBGP_.*|TestAccNetworkConfig_WireGuard)$'
bash examples/tgw-connect/validate-local.sh
```

The filtered acceptance tests use local HTTPS fixtures. The script downloads only the AWS provider. For an offline run with dependencies cached, pass the absolute path to an existing Terraform plugin mirror containing `registry.terraform.io/hashicorp/aws/6.75.0/<platform>` as the script's first argument. Expect a successful validation and `true`. Local checksum warnings are normal for a filesystem mirror. Rebuild in a fresh directory after source changes.

## Dependencies and addresses

1. The cluster lookup checks both member UUIDs. The transport route makes the remote GRE endpoints reachable. AWS Connect creates a peer per member on the VPC attachment. Its learned routes propagate into the application route table. The Connect return table receives routes from the selected application attachments.
2. Each member owns a local `gre-tgw` tunnel with MTU 1476. Member a uses destination 172.31.255.10 and 169.254.100.1/29. Member b uses 172.31.255.11 and 169.254.100.9/29. Host 1 of each /29 is the BGP router ID. Hosts 2 and 3 are AWS peers.
3. The cluster VPN interface depends on both tunnels and the VPN attachment. Inside NAT maps each application CIDR to itself. Outside NAT maps the customer CIDR to itself with proxy ARP off.
4. Routers wait for the VPN interface and AWS peers. Each group has an active-member-only export policy for reachable customer prefixes. The two BGP peers per member depend on those policies.

## Adopt an existing lab

Verify the AWS account and region, TGW, Trustgrid API host, organization, cluster, members and VPN against the test assignment. Record both members' network and effective VPN configuration, BGP neighbors and advertisements, route tables and pending changes. Use credentials from the environment. Copy `terraform.tfvars.example` to `terraform.tfvars` in the temporary directory and supply actual values. Match the existing validation CIDR, NAT order and descriptions, tunnel names, BGP names, router mode and routes. Keep state and secrets private.

Use one owning state. For a lab already managed by Terraform, update that configuration and provider installation in its existing workspace. Preserve its backend and lock file history. Reuse matching resource addresses or move them within state. Reconcile AWS resources first. Import existing AWS objects into their owning addresses per the installed AWS provider's import formats, or reference them from the existing AWS configuration. A plan proposing duplicate AWS objects is a stop condition.

For a fresh isolated adoption test, change into the initialized directory. Set the shell variables below to verified identifiers. Use these commands only for existing objects absent from the selected state. The keys match the sample member keys.

```bash
terraform import 'tg_network_config.member["a"]' "node/$NODE_A/gre/gre-tgw"
terraform import 'tg_network_config.member["b"]' "node/$NODE_B/gre/gre-tgw"
terraform import tg_vpn_attachment.gateway "cluster/$CLUSTER_FQDN/$VPN_NAME"
terraform import tg_vpn_interface.connect "cluster/$CLUSTER_FQDN/$VPN_NAME/gre-tgw"
terraform import 'tg_bgp_router.member["a"]' "$NODE_A"
terraform import 'tg_bgp_peer_group.aws["a"]' "$NODE_A/$GROUP_A"
terraform import 'tg_bgp_export_policy.customers["a"]' "$NODE_A/$GROUP_A/$POLICY_A"
terraform import 'tg_bgp_peer.aws["a-2"]' "$NODE_A/$GROUP_A/$PEER_A2"
terraform import 'tg_bgp_peer.aws["a-3"]' "$NODE_A/$GROUP_A/$PEER_A3"
terraform import 'tg_bgp_router.member["b"]' "$NODE_B"
terraform import 'tg_bgp_peer_group.aws["b"]' "$NODE_B/$GROUP_B"
terraform import 'tg_bgp_export_policy.customers["b"]' "$NODE_B/$GROUP_B/$POLICY_B"
terraform import 'tg_bgp_peer.aws["b-2"]' "$NODE_B/$GROUP_B/$PEER_B2"
terraform import 'tg_bgp_peer.aws["b-3"]' "$NODE_B/$GROUP_B/$PEER_B3"
terraform plan -detailed-exitcode
```

Expect exit 0 after adoption. Exit 2 means there are proposed changes. Inspect each difference before applying. Exit 1 means an error.

**Ownership matters.** `managed_gre` scopes the resource to the named tunnel. Portal accepts a whole network document, so the provider reads it immediately before writing and preserves the other entries. Serialize network edits and avoid concurrent external writers. A full network import uses `node/UUID` or `cluster/FQDN` and requires HCL for the entire network. Never manage a full network and a scoped tunnel on the same node. Removing `managed_gre` in place is blocked. Node VPN objects use `node/UUID/NETWORK` and `node/UUID/NETWORK/INTERFACE`.

## Resume live verification

Use an approved disposable lab and one change at a time. Stop on the first unexpected plan or readback.

- Verify both member tunnel endpoints, interface type and effective NATs. Change one tunnel description and compare all interfaces, routes, VRFs, unrelated tunnels and the other member with the baseline. Restore it and require a clean plan.
- On an established peer, check MED 0, an alternate value and reset to 100. Omission preserves the current value. Check peer advertisements and stable group IDs after each edit.
- Test ordered overlapping matches, exact/configured/matched/combined modes, advertised override and clearing it, network selection and removal. Verify the active member advertises the expected prefixes. Confirm action prefixes survive.
- Exercise an isolated NAT rule and dynamic import/export route through create, update and removal. Verify both members' effective configurations. During an approved failover, record peer transitions, prefix withdrawal and re-advertisement, and bidirectional application traffic.
- Restore the baseline, verify both members and pending changes, and require a final clean plan. Never destroy imported infrastructure for cleanup. Network resource deletion releases state ownership and retains the network, including GRE. Router deletion disables BGP and group deletion removes children.

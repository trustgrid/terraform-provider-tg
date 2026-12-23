resource "tg_bgp_router" "member" {
  for_each   = local.members
  node_id    = each.value.node_id
  router_id  = cidrhost(each.value.inside, 1)
  asn        = var.deployment.appliance_asn
  enabled    = true
  client     = true
  depends_on = [tg_vpn_interface.connect, aws_ec2_transit_gateway_connect_peer.member]
}

resource "tg_bgp_peer_group" "aws" {
  for_each = tg_bgp_router.member
  node_id  = each.value.node_id
  name     = "aws-connect"
}

resource "tg_bgp_export_policy" "customers" {
  for_each   = tg_bgp_peer_group.aws
  node_id    = each.value.node_id
  group_id   = each.value.id
  name       = "reachable-customers"
  action     = "allow"
  cluster    = true
  network_id = tonumber(data.tg_virtual_network.vpn.id)

  match_prefix {
    prefix = var.deployment.customer_cidr
    mode   = "matched"
  }
}

resource "tg_bgp_peer" "aws" {
  for_each   = local.peers
  node_id    = tg_bgp_peer_group.aws[each.value.member].node_id
  group_id   = tg_bgp_peer_group.aws[each.value.member].id
  name       = "aws-${split(".", each.value.ip)[3]}"
  ip         = each.value.ip
  asn        = var.deployment.aws_asn
  depends_on = [tg_bgp_export_policy.customers]
}

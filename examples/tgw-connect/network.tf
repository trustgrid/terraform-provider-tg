locals {
  tunnel_name = "gre-tgw"
}

resource "tg_network_config" "member" {
  for_each    = local.members
  node_id     = each.value.node_id
  managed_gre = local.tunnel_name

  tunnel {
    name        = local.tunnel_name
    type        = "gre"
    destination = each.value.aws_outer
    ip          = "${cidrhost(each.value.inside, 1)}/29"
    enabled     = true
    mtu         = 1476
  }

  depends_on = [data.tg_cluster.gateway, aws_route.gre_transport]
}

resource "tg_vpn_attachment" "gateway" {
  cluster_fqdn    = data.tg_cluster.gateway.fqdn
  network         = data.tg_virtual_network.vpn.name
  validation_cidr = var.deployment.validation_cidr
}

resource "tg_vpn_interface" "connect" {
  cluster_fqdn   = tg_vpn_attachment.gateway.cluster_fqdn
  network        = tg_vpn_attachment.gateway.network
  interface_name = local.tunnel_name

  dynamic "inside_nat" {
    for_each = var.deployment.application_cidrs
    content {
      network_cidr = inside_nat.value
      local_cidr   = inside_nat.value
    }
  }

  outside_nat {
    network_cidr = var.deployment.customer_cidr
    local_cidr   = var.deployment.customer_cidr
    proxy_arp    = false
  }

  depends_on = [tg_network_config.member]
}

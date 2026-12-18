
resource "tg_vpn_attachment" "tftest1" {
  cluster_fqdn    = "your-cluster.trustgrid.io"
  network         = "your-network-name"
  validation_cidr = "10.10.14.0/24"
}

resource "tg_vpn_attachment" "tftest1" {
  node_id         = "35ee5516-c6d5-409b-b1ba-6aa2d0dd92fcf"
  network         = "your-vnet-name"
  ip              = "10.10.14.4"
  validation_cidr = "10.10.14.0/24"
}

# An agent on a virtual network that has an IP pool: leave ip unset and the
# API assigns the next free pool address, exported as ip.
resource "tg_vpn_attachment" "agent" {
  node_id = "0b6b1c0e-6f0c-4c52-9d5e-5c8c2f6d1a37"
  network = "your-vnet-name"

  depends_on = [tg_virtual_network_ip_pool.agents]
}

output "agent_ip" {
  value = tg_vpn_attachment.agent.ip
}

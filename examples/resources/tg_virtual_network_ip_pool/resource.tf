resource "tg_virtual_network" "agents" {
  name   = "agents"
  no_nat = true
}

resource "tg_virtual_network_ip_pool" "agents" {
  network     = tg_virtual_network.agents.name
  cidr        = "10.20.0.0/24"
  description = "agent management addresses"
}

# An agent attached with no ip gets the next free address from the pool.
# depends_on makes the pool exist (and be committed) before the attachment,
# and makes a destroy remove the attachment before the pool.
resource "tg_vpn_attachment" "agent" {
  node_id = "35ee5516-c6d5-409b-b1ba-6aa2d0dd92fc"
  network = tg_virtual_network.agents.name

  depends_on = [tg_virtual_network_ip_pool.agents]
}

output "agent_ip" {
  value = tg_vpn_attachment.agent.ip
}

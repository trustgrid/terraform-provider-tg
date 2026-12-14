
resource "tg_virtual_network_access_rule" "acl1" {
  action      = "allow"
  network     = "my-network"
  line_number = 10
  dest        = "0.0.0.0/0"
  source      = "0.0.0.0/0"
  protocol    = "icmp"
  description = "allow ping"
}
# The source (and the destination) can also name a network object or a
# network group in the same virtual network.
resource "tg_virtual_network_access_rule" "from_group" {
  action      = "allow"
  network     = "my-network"
  line_number = 20
  source      = "edge-hosts"
  dest        = "10.20.30.0/24"
  protocol    = "tcp"
  ports       = "443"
  description = "allow https from the edge-hosts group"
}

resource "tg_bgp_peer" "example" {
  node_id  = tg_bgp_router.example.node_id
  group_id = tg_bgp_peer_group.example.id
  name     = "upstream-1"
  ip       = "192.0.2.2"
  asn      = 65002
}

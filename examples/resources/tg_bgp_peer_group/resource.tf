resource "tg_bgp_peer_group" "example" {
  node_id = tg_bgp_router.example.node_id
  name    = "upstream"
}

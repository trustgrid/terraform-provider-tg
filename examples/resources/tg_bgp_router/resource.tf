resource "tg_bgp_router" "example" {
  node_id   = "d70e7d73-2a1c-4388-bbb1-08ca2fd39f48"
  enabled   = true
  client    = false
  router_id = "192.0.2.1"
  asn       = 65001
  med       = 100
}

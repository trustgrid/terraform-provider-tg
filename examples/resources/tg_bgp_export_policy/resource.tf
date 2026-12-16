resource "tg_bgp_export_policy" "example" {
  node_id    = tg_bgp_router.example.node_id
  group_id   = tg_bgp_peer_group.example.id
  name       = "vpn-exports"
  action     = "allow"
  cluster    = true
  network_id = 1955

  match_prefix {
    prefix      = "10.0.1.0/24"
    mode        = "exact"
    advertised  = "192.168.1.0/24"
    description = "Advertise a translated prefix"
  }

  match_prefix {
    prefix = "10.0.0.0/16"
    mode   = "matched"
  }
}

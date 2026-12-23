resource "aws_route" "gre_transport" {
  route_table_id         = var.deployment.lan_route_table_id
  destination_cidr_block = var.deployment.tgw_cidr
  transit_gateway_id     = var.deployment.transit_gateway_id
}

resource "aws_ec2_transit_gateway_connect" "gateway" {
  transport_attachment_id                         = var.deployment.transport_attachment_id
  transit_gateway_id                              = var.deployment.transit_gateway_id
  transit_gateway_default_route_table_association = false
  transit_gateway_default_route_table_propagation = false
}

resource "aws_ec2_transit_gateway_connect_peer" "member" {
  for_each                      = local.members
  transit_gateway_attachment_id = aws_ec2_transit_gateway_connect.gateway.id
  peer_address                  = each.value.lan_ip
  transit_gateway_address       = each.value.aws_outer
  inside_cidr_blocks            = [each.value.inside]
  bgp_asn                       = var.deployment.appliance_asn
}

# Routes learned over Connect go to the application table.
resource "aws_ec2_transit_gateway_route_table_propagation" "customers" {
  transit_gateway_attachment_id  = aws_ec2_transit_gateway_connect.gateway.id
  transit_gateway_route_table_id = var.deployment.app_route_table_id
}

# Only the selected application attachments propagate into the return table.
resource "aws_ec2_transit_gateway_route_table" "return" {
  transit_gateway_id = var.deployment.transit_gateway_id
}

resource "aws_ec2_transit_gateway_route_table_association" "connect" {
  transit_gateway_attachment_id  = aws_ec2_transit_gateway_connect.gateway.id
  transit_gateway_route_table_id = aws_ec2_transit_gateway_route_table.return.id
}

resource "aws_ec2_transit_gateway_route_table_propagation" "applications" {
  for_each                       = var.deployment.app_attachments
  transit_gateway_attachment_id  = each.value
  transit_gateway_route_table_id = aws_ec2_transit_gateway_route_table.return.id
}

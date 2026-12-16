terraform {
  required_version = ">= 1.9"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.75"
    }
    tg = {
      source = "trustgrid/tg"
      # Local preview build. Replace with a release containing GRE support.
      version = "= 0.0.287"
    }
  }
}

variable "deployment" {
  description = "Existing AWS transport, application attachments and Trustgrid cluster."
  type = object({
    region                  = string
    account_id              = string
    transit_gateway_id      = string
    transport_attachment_id = string
    app_route_table_id      = string
    lan_route_table_id      = string
    tgw_cidr                = string
    app_attachments         = map(string)
    api_host                = string
    org_id                  = string
    cluster_fqdn            = string
    vpn_name                = string
    customer_cidr           = string
    application_cidrs       = list(string)
    validation_cidr         = optional(string)
    appliance_asn           = number
    aws_asn                 = number
    members = map(object({
      node_id   = string
      lan_ip    = string
      aws_outer = string
      inside    = string
    }))
  })
  validation {
    condition = length(var.deployment.members) == 2 && alltrue([
      for field in ["node_id", "lan_ip", "aws_outer", "inside"] :
      length(distinct([for m in values(var.deployment.members) : m[field]])) == 2
    ]) && alltrue([for m in values(var.deployment.members) : can(cidrnetmask(m.inside)) && try(m.inside == "${cidrhost(m.inside, 0)}/29", false)])
    error_message = "Supply two distinct member UUIDs, LAN IPs, AWS tunnel endpoints and IPv4 /29 networks."
  }
}

provider "aws" {
  region              = var.deployment.region
  allowed_account_ids = [var.deployment.account_id]
}

provider "tg" {
  api_host = var.deployment.api_host
  org_id   = var.deployment.org_id
}

data "tg_cluster" "gateway" {
  fqdn = var.deployment.cluster_fqdn
  lifecycle {
    postcondition {
      condition     = toset([for m in self.members : m.uid]) == toset([for m in var.deployment.members : m.node_id])
      error_message = "The selected cluster must contain exactly the two specified members."
    }
  }
}

data "tg_virtual_network" "vpn" {
  name = var.deployment.vpn_name
}

locals {
  members = var.deployment.members
  peers = merge([for key, m in local.members : {
    for host in [2, 3] : "${key}-${host}" => {
      member = key
      ip     = cidrhost(m.inside, host)
    }
  }]...)
}

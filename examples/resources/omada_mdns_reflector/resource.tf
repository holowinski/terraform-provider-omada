# Reflected by the access points, between two VLANs
resource "omada_mdns_reflector" "media" {
  name         = "Media to Main"
  profile_ids  = ["buildIn-1"] # service profile IDs
  service_vlan = "40"          # where services advertise
  client_vlan  = "10"          # where clients discover
}

# Reflected by the gateway, between networks
resource "omada_mdns_reflector" "tv" {
  name                = "TV to Main"
  type                = "gateway"
  profile_ids         = ["buildIn-1"]
  service_network_ids = [omada_network.iot.id]
  client_network_ids  = [omada_network.main.id]
}

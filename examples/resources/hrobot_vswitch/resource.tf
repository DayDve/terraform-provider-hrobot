resource "hrobot_vswitch" "lan" {
  name    = "lan"
  vlan    = 4000
  servers = [hrobot_server.app.server_number, hrobot_auction_server.worker.server_number]
}

# Coupling with a Hetzner Cloud network is configured with the hcloud provider.
resource "hcloud_network_subnet" "robot" {
  network_id   = hcloud_network.main.id
  type         = "vswitch"
  network_zone = "eu-central"
  ip_range     = "10.0.1.0/24"
  vswitch_id   = hrobot_vswitch.lan.id
}

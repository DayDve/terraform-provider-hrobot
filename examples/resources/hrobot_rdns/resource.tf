resource "hrobot_rdns" "app" {
  ip  = hrobot_server.app.ipv4_address
  ptr = "app.example.com"
}

# Any address of the IPv6 subnet of a server.
resource "hrobot_rdns" "app_v6" {
  ip  = cidrhost("${hrobot_server.app.ipv6_network}/64", 1)
  ptr = "app.example.com"
}

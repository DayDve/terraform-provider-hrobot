# The firewall is stateless: answers to connections need rules of their own.
resource "hrobot_firewall" "app" {
  server_number = hrobot_server.app.server_number

  input = [
    { name = "ssh", ip_version = "ipv4", src_ip = "203.0.113.0/24", protocol = "tcp", dst_port = "22", action = "accept" },
    { name = "https", ip_version = "ipv4", protocol = "tcp", dst_port = "443", action = "accept" },
    { name = "tcp replies", ip_version = "ipv4", protocol = "tcp", dst_port = "32768-65535", tcp_flags = "ack", action = "accept" },
    { name = "dns replies", ip_version = "ipv4", protocol = "udp", src_port = "53", action = "accept" },
  ]
  output = [{ name = "all", action = "accept" }]
}

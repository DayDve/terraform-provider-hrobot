data "hrobot_server" "app" {
  server_number = 1234567
}

output "app_ip" {
  value = data.hrobot_server.app.ipv4_address
}

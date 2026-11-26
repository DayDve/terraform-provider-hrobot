data "hrobot_servers" "all" {}

# Servers in Falkenstein that are not cancelled.
output "fsn_servers" {
  value = [
    for s in data.hrobot_servers.all.servers : s.server_number
    if startswith(s.datacenter, "FSN1") && !s.cancelled
  ]
}

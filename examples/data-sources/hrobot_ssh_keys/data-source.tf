data "hrobot_ssh_keys" "all" {}

output "fingerprints" {
  value = data.hrobot_ssh_keys.all.keys[*].fingerprint
}

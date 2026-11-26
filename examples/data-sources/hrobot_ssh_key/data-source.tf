# Exactly one of name or fingerprint.
data "hrobot_ssh_key" "admin" {
  name = "admin"
}

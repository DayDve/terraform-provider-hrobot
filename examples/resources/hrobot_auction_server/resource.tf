# Ordering needs HROBOT_ALLOW_SERVER_ORDER=true, destroying HROBOT_ALLOW_SERVER_CANCEL=true.
resource "hrobot_ssh_key" "me" {
  name       = "me"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "hrobot_auction_server" "worker" {
  product_id      = 2345678          # lot ID from https://www.hetzner.com/sb/
  addons          = ["primary_ipv4"] # without it the server has no IPv4 address
  authorized_keys = [hrobot_ssh_key.me.fingerprint]
  dist            = "Ubuntu 24.04 LTS base" # installed after delivery; without it the server stays in the rescue system
  name            = "worker"
}

# Fingerprints to check the host keys against before the first SSH connection; if Robot
# reports them late, a refresh fills them in.
output "worker_host_keys" {
  value = hrobot_auction_server.worker.host_key_fingerprints
}

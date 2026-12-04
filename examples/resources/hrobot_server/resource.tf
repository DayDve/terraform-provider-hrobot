# Ordering needs HROBOT_ALLOW_SERVER_ORDER=true, destroying HROBOT_ALLOW_SERVER_CANCEL=true;
# reinstalling HROBOT_ALLOW_SERVER_REINSTALL=true, booting the rescue system HROBOT_ALLOW_SERVER_RESET=true.
resource "hrobot_ssh_key" "me" {
  name       = "me"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "hrobot_server" "app" {
  product_id      = "AX42-1" # see data.hrobot_server_products
  location        = "FSN1"
  addons          = ["primary_ipv4"] # without it the server has no IPv4 address
  authorized_keys = [hrobot_ssh_key.me.fingerprint]
  dist            = "Ubuntu 24.04 LTS base" # installed after delivery; without it the server stays in the rescue system
  name            = "app"

  timeouts {
    create = "4h"
  }
}

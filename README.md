# terraform-provider-hrobot

Terraform / OpenTofu provider for the [Hetzner Robot webservice](https://robot.hetzner.com/doc/webservice/en.html):
dedicated servers, SSH keys, vSwitches, firewalls and reverse DNS. It does what the Robot web
interface does, through the API only: Terraform never connects to the servers it manages.

> **Status:** early development, not published yet.

| Resource | Data sources |
|---|---|
| `hrobot_ssh_key` | `hrobot_ssh_key`, `hrobot_ssh_keys` |
| `hrobot_server` | `hrobot_server`, `hrobot_servers`, `hrobot_server_products` |
| `hrobot_auction_server` | |
| `hrobot_vswitch` | `hrobot_vswitch` |
| `hrobot_firewall` | |
| `hrobot_rdns` | |

```hcl
terraform {
  required_providers {
    hrobot = {
      source = "daydve/hrobot"
    }
  }
}

variable "hrobot_password" {
  type      = string
  sensitive = true
}

provider "hrobot" {
  username = "#ws+abcdefgh"      # or HROBOT_USERNAME
  password = var.hrobot_password # or HROBOT_PASSWORD
}
```

Anything that costs money or destroys data needs an explicit environment variable, such as
`HROBOT_ALLOW_SERVER_ORDER=true`; without it the plan fails. See
[Safety switches](DESIGN.md#safety-switches) and the generated docs in [docs/](docs/).

- Design and decisions: [DESIGN.md](DESIGN.md)
- How we work: [CONTRIBUTING.md](CONTRIBUTING.md)

## License

Copyright 2026 Vitaliy Elin. Licensed under the [Mozilla Public License 2.0](LICENSE).

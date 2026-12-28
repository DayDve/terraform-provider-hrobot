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

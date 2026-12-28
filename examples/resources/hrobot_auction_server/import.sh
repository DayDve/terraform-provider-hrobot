# The ID is the server number; only servers ordered from the auction can be imported.
# product_id and authorized_keys are taken from the configuration as they are; addons are
# checked against the server's IPv4 address. Leave dist and boot out until Terraform is to
# reinstall or reset the server.
terraform import hrobot_auction_server.worker 123456

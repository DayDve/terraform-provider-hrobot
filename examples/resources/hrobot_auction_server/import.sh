# The ID is the server number; only servers bought in the auction can be imported.
# product_id is taken from the configuration as is, addons are checked against the
# server's IPv4 address. Leave dist and boot out until Terraform is to reinstall or reset it.
terraform import hrobot_auction_server.worker 123456

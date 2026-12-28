# The ID is the server number. product_id, location, addons and authorized_keys are taken
# from the configuration on the next apply, which fails unless product_id is of the server's
# product, location is where the server is, and addons agree with its IPv4 address. Leave dist
# and boot out until Terraform is to reinstall or reset the server.
terraform import hrobot_server.app 123456

# The ID is the server number. product_id, location, addons and authorized_keys are taken
# from the configuration on the next apply, after checking what can be checked against the
# server. Leave dist and boot out until Terraform is to reinstall or reset the server.
terraform import hrobot_server.app 123456

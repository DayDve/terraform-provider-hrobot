# The ID is the IP address. An entry set outside Terraform is imported rather than created:
# create refuses to replace it.
terraform import hrobot_rdns.app 203.0.113.1

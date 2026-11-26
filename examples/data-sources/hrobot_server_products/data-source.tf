data "hrobot_server_products" "all" {}

# Variants of AX42 with their hardware: pick the product_id to order.
output "ax42_variants" {
  value = {
    for id, p in data.hrobot_server_products.all.products : id => p.description
    if startswith(id, "AX42-")
  }
}

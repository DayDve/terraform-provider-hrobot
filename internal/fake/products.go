package fake

import "net/http"

// Product is a standard product in the fake catalog, as Robot lists it.
type Product struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description []string `json:"description"`
	Traffic     string   `json:"traffic"`
	Dists       []string `json:"dist"`
	Locations   []string `json:"location"`
	Addons      []Addon  `json:"orderable_addons"`
}

// Addon is something that can be ordered with a product.
type Addon struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Min  int    `json:"min"`
	Max  int    `json:"max"`
}

// WithProducts starts the fake with the given catalog of standard products.
func WithProducts(products ...Product) Option {
	return func(o *options) { o.products = append(o.products, products...) }
}

// registerProducts serves the catalog of standard products.
func registerProducts(mux *http.ServeMux, products []Product) {
	mux.HandleFunc("GET /order/server/product", func(w http.ResponseWriter, _ *http.Request) {
		writeList(w, "product", products, "NOT_FOUND", "No products found")
	})
}

package components

import "context"

// DefaultBrandName names the product when the deployment configures none.
const DefaultBrandName = "Chat"

// Brand is what the deployment calls the product. The handler stores it in
// the request context, so every template reads the same value and none
// names a brand itself.
type Brand struct {
	Name string
}

type brandKey struct{}

// WithBrand returns ctx carrying brand.
func WithBrand(ctx context.Context, brand Brand) context.Context {
	return context.WithValue(ctx, brandKey{}, brand)
}

// BrandFrom returns the brand ctx carries, or the default one.
func BrandFrom(ctx context.Context) Brand {
	if brand, ok := ctx.Value(brandKey{}).(Brand); ok && brand.Name != "" {
		return brand
	}
	return Brand{Name: DefaultBrandName}
}

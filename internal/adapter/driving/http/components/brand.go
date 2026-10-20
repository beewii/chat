package components

import "context"

// DefaultBrandName names the product when the deployment configures none.
const DefaultBrandName = "Chat"

// Brand is how the deployment presents the product. The HTTP handler stores
// it in the request context, so every template reads the same value and none
// names a brand itself. Empty URLs mean the brand has no such file.
type Brand struct {
	Name          string
	Tagline       string
	SourceURL     string
	LogoURL       string
	FaviconURL    string
	StylesheetURL string
}

type brandKey struct{}

// WithBrand returns ctx carrying brand.
func WithBrand(ctx context.Context, brand Brand) context.Context {
	return context.WithValue(ctx, brandKey{}, brand)
}

// BrandFrom returns the brand ctx carries, with the default name when it
// carries none.
func BrandFrom(ctx context.Context) Brand {
	brand, _ := ctx.Value(brandKey{}).(Brand)
	if brand.Name == "" {
		brand.Name = DefaultBrandName
	}
	return brand
}

// PageTitle is the document title of a page: its own title, then the brand.
func PageTitle(ctx context.Context, title string) string {
	return title + " - " + BrandFrom(ctx).Name
}

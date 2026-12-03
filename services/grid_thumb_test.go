package services

import "testing"

func TestGridThumbURL(t *testing.T) {
	cases := map[string]string{
		"https://res.cloudinary.com/x/image/upload/v1/sale/a.jpg":               "https://res.cloudinary.com/x/image/upload/" + GridThumbTransform + "/v1/sale/a.jpg",
		"https://res.cloudinary.com/x/image/upload/w_400,c_limit/v1/sale/a.jpg": "https://res.cloudinary.com/x/image/upload/w_400,c_limit/v1/sale/a.jpg",
		"https://vintagealwaystrue.id.vn/storage/sale/a.jpg":                    "https://vintagealwaystrue.id.vn/storage/sale/a.jpg",
	}
	for in, want := range cases {
		if got := GridThumbURL(in); got != want {
			t.Errorf("GridThumbURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDeliveryURL(t *testing.T) {
	base := "https://res.cloudinary.com/x/image/upload/"
	cases := map[string]string{
		base + "v1/sale/a.jpg":                          base + DeliveryTransform + "/v1/sale/a.jpg",
		base + "sale/1794_ummm.jpg":                     base + DeliveryTransform + "/sale/1794_ummm.jpg",
		base + "w_400,c_limit/v1/sale/a.jpg":            base + "w_400,c_limit/v1/sale/a.jpg",
		base + "fl_strip_profile,q_auto:good,f_jpg/v1":  base + "fl_strip_profile,q_auto:good,f_jpg/v1",
		base + DeliveryTransform + "/v1/sale/a.jpg":     base + DeliveryTransform + "/v1/sale/a.jpg",
		"https://vintagealwaystrue.id.vn/storage/a.jpg": "https://vintagealwaystrue.id.vn/storage/a.jpg",
		"": "",
	}
	for in, want := range cases {
		if got := DeliveryURL(in); got != want {
			t.Errorf("DeliveryURL(%q) = %q, want %q", in, got, want)
		}
	}
	// A grid thumb of a delivery URL replaces the generic transform instead of chaining it.
	if got, want := GridThumbURL(DeliveryURL(base+"v1/a.jpg")), base+GridThumbTransform+"/v1/a.jpg"; got != want {
		t.Errorf("GridThumbURL(DeliveryURL) = %q, want %q", got, want)
	}
}

func TestShareTransformURL(t *testing.T) {
	base := "https://res.cloudinary.com/x/image/upload/"
	got := CloudinaryTransformURL(base+"v1/sale/a.jpg", ShareTransform)
	if want := base + ShareTransform + "/v1/sale/a.jpg"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if again := CloudinaryTransformURL(got, ShareTransform); again != got {
		t.Errorf("transform applied twice: %q", again)
	}
}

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

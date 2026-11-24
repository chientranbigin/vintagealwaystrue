package services

import "testing"

func TestCloudinaryTransformURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			"https://res.cloudinary.com/demo/image/upload/v123/sale/abc.heic",
			"https://res.cloudinary.com/demo/image/upload/w_1600,c_limit,f_jpg/v123/sale/abc.heic",
		},
		{ // already transformed: untouched
			"https://res.cloudinary.com/demo/image/upload/w_400/v123/sale/abc.jpg",
			"https://res.cloudinary.com/demo/image/upload/w_400/v123/sale/abc.jpg",
		},
		{"storage/sale/abc.jpg", "storage/sale/abc.jpg"},
		{"https://example.com/image/upload/x.jpg", "https://example.com/image/upload/x.jpg"},
	}
	for _, c := range cases {
		if got := CloudinaryTransformURL(c.in, "w_1600,c_limit,f_jpg"); got != c.want {
			t.Errorf("CloudinaryTransformURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestIsOwnCloudinaryURL(t *testing.T) {
	s := &StorageService{CloudName: "demo"}
	ok := []string{"https://res.cloudinary.com/demo/image/upload/v1/sale/a.jpg"}
	bad := []string{
		"http://res.cloudinary.com/demo/image/upload/v1/sale/a.jpg",
		"https://res.cloudinary.com/other/image/upload/v1/sale/a.jpg",
		"https://evil.com/demo/image/upload/a.jpg",
		"https://res.cloudinary.com.evil.com/demo/image/upload/a.jpg",
		"storage/sale/a.jpg",
	}
	for _, u := range ok {
		if !s.IsOwnCloudinaryURL(u) {
			t.Errorf("expected %q to be accepted", u)
		}
	}
	for _, u := range bad {
		if s.IsOwnCloudinaryURL(u) {
			t.Errorf("expected %q to be rejected", u)
		}
	}
}

func TestSignDirectUploadAndPublicID(t *testing.T) {
	s := &StorageService{CloudName: "demo", APIKey: "k", APISecret: "secret"}
	p := s.SignDirectUpload()
	if p["folder"] != "sale" || len(p["signature"]) != 40 || p["timestamp"] == "" {
		t.Fatalf("unexpected sign params: %v", p)
	}
	// Direct uploads get Cloudinary-generated ids inside sale/; deletion must still resolve them.
	if got := ExtractPublicID("https://res.cloudinary.com/demo/image/upload/v17/sale/x9k2a.jpg"); got != "sale/x9k2a" {
		t.Fatalf("ExtractPublicID = %q", got)
	}
}

package services

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

type StorageService struct {
	CloudName string
	APIKey    string
	APISecret string
	UploadDir string
	BaseURL   string
}

func NewStorageService() *StorageService {
	cloudName := os.Getenv("CLOUDINARY_CLOUD_NAME")
	if cloudName == "" {
		cloudName = "leq5n17r"
	}
	apiKey := os.Getenv("CLOUDINARY_API_KEY")
	if apiKey == "" {
		apiKey = "859827999643589"
	}
	apiSecret := os.Getenv("CLOUDINARY_API_SECRET")
	if apiSecret == "" {
		apiSecret = "2fLjdB1nZnBDenXAKKzh4tXAdug"
	}

	uploadDir := "./storage/sale"
	_ = os.MkdirAll(uploadDir, 0755)

	baseURL := os.Getenv("MEDIA_BASE_URL")
	if baseURL == "" {
		baseURL = "https://res.cloudinary.com/leq5n17r/image/upload/"
	}

	return &StorageService{
		CloudName: cloudName,
		APIKey:    apiKey,
		APISecret: apiSecret,
		UploadDir: uploadDir,
		BaseURL:   baseURL,
	}
}

// Upload processes a file header and returns the storage path / URL
func (s *StorageService) Upload(fileHeader *multipart.FileHeader) (string, error) {
	src, err := fileHeader.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()

	data, err := io.ReadAll(src)
	if err != nil {
		return "", err
	}

	return s.UploadBytes(data, fileHeader.Filename)
}

// UploadBytes uploads raw image bytes to Cloudinary with local storage fallback
func (s *StorageService) UploadBytes(data []byte, filename string) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" {
		ext = ".jpg"
	}
	timestamp := time.Now().UnixNano()
	storedFilename := fmt.Sprintf("%d_%s%s", timestamp, randomString(8), ext)

	// If Cloudinary CloudName is provided, upload to Cloudinary
	if s.CloudName != "" {
		cURL, err := s.uploadToCloudinary(data, storedFilename)
		if err == nil && cURL != "" {
			return cURL, nil
		}
		// If failed, fall back to local/remote storage
		fmt.Printf("Cloudinary upload failed: %v, falling back to local storage\n", err)
	}

	// Save to local storage
	localPath := filepath.Join(s.UploadDir, storedFilename)
	if err := os.WriteFile(localPath, data, 0644); err != nil {
		return "", err
	}

	// Return path format matching Laravel: "storage/sale/filename.jpg"
	return "storage/sale/" + storedFilename, nil
}

// CreateScaledThumbnail resizes image to maxWidth 400px and saves as _scaled.jpg
func (s *StorageService) CreateScaledThumbnail(sourceData []byte, sourceFilenameOrPath string) (string, error) {
	defer debug.FreeOSMemory()
	if len(sourceData) == 0 {
		return "", fmt.Errorf("sourceData is empty")
	}

	src, _, err := image.Decode(bytes.NewReader(sourceData))
	if err != nil {
		return "", fmt.Errorf("failed to decode image: %w", err)
	}

	bounds := src.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	maxWidth := 400
	newWidth := width
	newHeight := height

	if width > maxWidth {
		newWidth = maxWidth
		newHeight = int(float64(height) * (float64(maxWidth) / float64(width)))
		if newHeight < 1 {
			newHeight = 1
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, newWidth, newHeight))
	draw.BiLinear.Scale(dst, dst.Rect, src, bounds, draw.Over, nil)

	buf := &bytes.Buffer{}
	if err := jpeg.Encode(buf, dst, &jpeg.Options{Quality: 75}); err != nil {
		return "", fmt.Errorf("failed to encode scaled jpeg: %w", err)
	}

	scaledBytes := buf.Bytes()

	// Extract base name to name the scaled file
	base := filepath.Base(sourceFilenameOrPath)
	ext := filepath.Ext(base)
	baseWithoutExt := strings.TrimSuffix(base, ext)
	baseWithoutExt = strings.TrimSuffix(baseWithoutExt, "_scaled")
	scaledFilename := baseWithoutExt + "_scaled.jpg"

	// Upload to Cloudinary with public_id "sale/xxx_scaled"
	if s.CloudName != "" {
		_, err := s.uploadToCloudinary(scaledBytes, scaledFilename)
		if err == nil {
			return "sale/" + scaledFilename, nil
		}
	}

	// Local fallback
	localPath := filepath.Join(s.UploadDir, scaledFilename)
	_ = os.WriteFile(localPath, scaledBytes, 0644)

	return "sale/" + scaledFilename, nil
}

// CreateScaledThumbnailFromPath downloads or reads image and creates scaled thumbnail
func (s *StorageService) CreateScaledThumbnailFromPath(imagePath string) (string, error) {
	if imagePath == "" {
		return "", fmt.Errorf("imagePath is empty")
	}

	var data []byte
	var err error

	// If remote URL
	if strings.HasPrefix(imagePath, "http://") || strings.HasPrefix(imagePath, "https://") {
		client := &http.Client{Timeout: 30 * time.Second}
		// A pre-shrunk JPEG from Cloudinary is enough for a 400px thumbnail and keeps decode RAM low.
		resp, gErr := client.Get(CloudinaryTransformURL(imagePath, "w_1200,h_1200,c_limit,q_85,f_jpg"))
		if gErr != nil {
			return "", gErr
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("remote image returned HTTP %d", resp.StatusCode)
		}
		data, err = io.ReadAll(resp.Body)
	} else {
		// Local file path
		cleanPath := imagePath
		if !filepath.IsAbs(cleanPath) {
			if _, sErr := os.Stat(cleanPath); os.IsNotExist(sErr) {
				clean := strings.TrimPrefix(cleanPath, "/")
				if _, sErr2 := os.Stat(clean); sErr2 == nil {
					cleanPath = clean
				} else if _, sErr3 := os.Stat("storage/sale/" + filepath.Base(clean)); sErr3 == nil {
					cleanPath = "storage/sale/" + filepath.Base(clean)
				}
			}
		}
		data, err = os.ReadFile(cleanPath)
		if err != nil && s.BaseURL != "" {
			// Try download from CDN
			cdnURL := s.BaseURL
			if !strings.HasSuffix(cdnURL, "/") {
				cdnURL += "/"
			}
			cdnURL += strings.TrimPrefix(imagePath, "storage/")
			return s.CreateScaledThumbnailFromPath(cdnURL)
		}
	}

	if err != nil || len(data) == 0 {
		return "", fmt.Errorf("failed to read image data from %s: %v", imagePath, err)
	}

	return s.CreateScaledThumbnail(data, imagePath)
}

// CloudinaryUploadFolder is the folder that browser-direct uploads are signed for.
const CloudinaryUploadFolder = "sale"

// SignDirectUpload returns the signed params a browser needs to upload a file straight to Cloudinary,
// so image bytes never pass through (and are never billed as bandwidth on) this server.
func (s *StorageService) SignDirectUpload() map[string]string {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	paramsToSign := fmt.Sprintf("folder=%s&timestamp=%s%s", CloudinaryUploadFolder, ts, s.APISecret)
	hasher := sha1.New()
	hasher.Write([]byte(paramsToSign))
	return map[string]string{
		"cloud_name": s.CloudName,
		"api_key":    s.APIKey,
		"folder":     CloudinaryUploadFolder,
		"timestamp":  ts,
		"signature":  hex.EncodeToString(hasher.Sum(nil)),
		"upload_url": fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/image/upload", s.CloudName),
	}
}

// IsOwnCloudinaryURL reports whether rawURL points at an image in this account's Cloudinary storage.
func (s *StorageService) IsOwnCloudinaryURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" || u.Host != "res.cloudinary.com" {
		return false
	}
	return strings.HasPrefix(u.Path, "/"+s.CloudName+"/image/upload/")
}

// GridThumbTransform is the Cloudinary delivery transform used for list/grid thumbnails when a
// product has no pre-generated scaled thumbnail, so grids never download the 2-3 MB original.
const GridThumbTransform = "w_400,c_limit,q_auto,f_auto"

// GridThumbURL returns a small Cloudinary thumbnail URL for an original image URL
// (non-Cloudinary URLs are returned unchanged).
func GridThumbURL(originalURL string) string {
	return CloudinaryTransformURL(originalURL, GridThumbTransform)
}

// CloudinaryTransformURL injects a delivery transformation (e.g. "w_1600,c_limit,f_jpg") into a
// Cloudinary upload URL. Non-Cloudinary URLs, or URLs that already carry a transform, are returned as-is.
func CloudinaryTransformURL(rawURL, transform string) string {
	if !strings.Contains(rawURL, "res.cloudinary.com") {
		return rawURL
	}
	parts := strings.SplitN(rawURL, "/image/upload/", 2)
	if len(parts) != 2 || strings.HasPrefix(parts[1], "w_") || strings.HasPrefix(parts[1], "c_") {
		return rawURL
	}
	// Replace (not chain) the generic delivery transform added by DeliveryURL.
	rest := strings.TrimPrefix(parts[1], DeliveryTransform+"/")
	return parts[0] + "/image/upload/" + transform + "/" + rest
}

// ShareTransform is the light JPEG (max 1600px wide, q_auto:low) used when a product photo is
// shared or sent to a customer (Share Main / Share Detail, Copilot send). Matches shareImg() in
// resources/js/app.js.
const ShareTransform = "c_limit,w_1600,q_auto:low,f_jpg"

// DeliveryTransform lets Cloudinary pick the format (WebP/AVIF for browsers that accept it) and
// compression for images shown in the web UI. The stored original is never modified.
const DeliveryTransform = "f_auto,q_auto"

// DeliveryURL adds DeliveryTransform to a Cloudinary upload URL that has no transform yet.
// Use it only for URLs rendered in the browser; Facebook posts and Messenger photos keep the
// original URL. Non-Cloudinary URLs and URLs that already carry a transform are returned as-is.
func DeliveryURL(rawURL string) string {
	if !strings.Contains(rawURL, "res.cloudinary.com") {
		return rawURL
	}
	parts := strings.SplitN(rawURL, "/image/upload/", 2)
	if len(parts) != 2 || parts[1] == "" {
		return rawURL
	}
	first := parts[1]
	if i := strings.Index(first, "/"); i >= 0 {
		first = first[:i]
	}
	if isCloudinaryTransformSegment(first) {
		return rawURL
	}
	return parts[0] + "/image/upload/" + DeliveryTransform + "/" + parts[1]
}

// isCloudinaryTransformSegment reports whether a path segment looks like "w_400,c_limit" or
// "fl_strip_profile" rather than a version ("v123") or a folder ("sale").
func isCloudinaryTransformSegment(seg string) bool {
	for _, p := range strings.Split(seg, ",") {
		i := strings.Index(p, "_")
		if i < 1 || i > 3 {
			return false
		}
		for _, r := range p[:i] {
			if r < 'a' || r > 'z' {
				return false
			}
		}
	}
	return seg != ""
}

func (s *StorageService) uploadToCloudinary(fileData []byte, filename string) (string, error) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nameWithoutExt := strings.TrimSuffix(filename, filepath.Ext(filename))
	publicID := "sale/" + nameWithoutExt
	paramsToSign := fmt.Sprintf("public_id=%s&timestamp=%s%s", publicID, ts, s.APISecret)

	hasher := sha1.New()
	hasher.Write([]byte(paramsToSign))
	signature := hex.EncodeToString(hasher.Sum(nil))

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(fileData); err != nil {
		return "", err
	}

	_ = writer.WriteField("api_key", s.APIKey)
	_ = writer.WriteField("public_id", publicID)
	_ = writer.WriteField("timestamp", ts)
	_ = writer.WriteField("signature", signature)
	_ = writer.Close()

	endpoint := fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/image/upload", s.CloudName)
	req, err := http.NewRequest("POST", endpoint, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("cloudinary error: %s", string(respBytes))
	}

	var res struct {
		SecureURL string `json:"secure_url"`
		URL       string `json:"url"`
	}
	if err := json.Unmarshal(respBytes, &res); err != nil {
		return "", err
	}

	if res.SecureURL != "" {
		return res.SecureURL, nil
	}
	return res.URL, nil
}

func randomString(length int) string {
	const charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, length)
	for i := range b {
		b[i] = charset[time.Now().UnixNano()%int64(len(charset))]
	}
	return string(b)
}

// ExtractPublicID extracts the Cloudinary public_id (e.g. "sale/abc") from any image path or URL
func ExtractPublicID(pathOrURL string) string {
	pathOrURL = strings.TrimSpace(pathOrURL)
	if pathOrURL == "" {
		return ""
	}
	// If it's a URL, parse its Path
	if strings.HasPrefix(pathOrURL, "http://") || strings.HasPrefix(pathOrURL, "https://") {
		if u, err := url.Parse(pathOrURL); err == nil && u.Path != "" {
			pathOrURL = u.Path
		}
	}
	// Extract filename after /sale/ or sale/
	var filename string
	if idx := strings.Index(pathOrURL, "/sale/"); idx != -1 {
		filename = pathOrURL[idx+6:]
	} else if strings.HasPrefix(pathOrURL, "sale/") {
		filename = strings.TrimPrefix(pathOrURL, "sale/")
	} else {
		filename = filepath.Base(pathOrURL)
	}
	ext := filepath.Ext(filename)
	baseWithoutExt := strings.TrimSuffix(filename, ext)
	baseWithoutExt = strings.Trim(baseWithoutExt, "/")
	if baseWithoutExt == "" || baseWithoutExt == "." {
		return ""
	}
	return "sale/" + baseWithoutExt
}

// CloudinaryAsset is one uploaded image as reported by the Admin API.
type CloudinaryAsset struct {
	PublicID  string    `json:"public_id"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
}

// ListCloudinaryAssets lists every uploaded image whose public_id starts with prefix
// (Admin API, 500 per call; each call counts against the hourly Admin API limit).
func (s *StorageService) ListCloudinaryAssets(prefix string) ([]CloudinaryAsset, error) {
	if s.CloudName == "" || s.APIKey == "" || s.APISecret == "" {
		return nil, fmt.Errorf("cloudinary is not configured")
	}
	client := &http.Client{Timeout: 60 * time.Second}
	var all []CloudinaryAsset
	cursor := ""
	for page := 0; page < 400; page++ {
		q := url.Values{}
		q.Set("max_results", "500")
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if cursor != "" {
			q.Set("next_cursor", cursor)
		}
		req, err := http.NewRequest("GET", fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/resources/image/upload?%s", s.CloudName, q.Encode()), nil)
		if err != nil {
			return nil, err
		}
		req.SetBasicAuth(s.APIKey, s.APISecret)
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("cloudinary list request failed: %w", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("cloudinary list error (status %d): %s", resp.StatusCode, string(body))
		}
		var res struct {
			Resources  []CloudinaryAsset `json:"resources"`
			NextCursor string            `json:"next_cursor"`
		}
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, fmt.Errorf("cloudinary list decode: %w", err)
		}
		all = append(all, res.Resources...)
		if res.NextCursor == "" {
			return all, nil
		}
		cursor = res.NextCursor
	}
	return nil, fmt.Errorf("cloudinary list: too many pages")
}

// DeleteFromCloudinary deletes multiple assets from Cloudinary in batches of up to 100
func (s *StorageService) DeleteFromCloudinary(publicIDs []string) (int, error) {
	if s.CloudName == "" || s.APIKey == "" || s.APISecret == "" || len(publicIDs) == 0 {
		return 0, nil
	}

	totalDeleted := 0
	batchSize := 100
	client := &http.Client{Timeout: 60 * time.Second}

	for i := 0; i < len(publicIDs); i += batchSize {
		end := i + batchSize
		if end > len(publicIDs) {
			end = len(publicIDs)
		}
		chunk := publicIDs[i:end]

		endpoint := fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/resources/image/upload", s.CloudName)
		req, err := http.NewRequest("DELETE", endpoint, nil)
		if err != nil {
			return totalDeleted, err
		}
		req.SetBasicAuth(s.APIKey, s.APISecret)

		q := req.URL.Query()
		for _, pid := range chunk {
			q.Add("public_ids[]", pid)
		}
		req.URL.RawQuery = q.Encode()

		resp, err := client.Do(req)
		if err != nil {
			return totalDeleted, fmt.Errorf("cloudinary delete request failed: %w", err)
		}

		respBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return totalDeleted, fmt.Errorf("cloudinary delete error (status %d): %s", resp.StatusCode, string(respBytes))
		}

		var res struct {
			Deleted map[string]string `json:"deleted"`
		}
		if err := json.Unmarshal(respBytes, &res); err == nil {
			for _, status := range res.Deleted {
				if status == "deleted" {
					totalDeleted++
				}
			}
		}
	}

	return totalDeleted, nil
}

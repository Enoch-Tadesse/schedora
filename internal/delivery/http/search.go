package http

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/usecase"
)

// Search, photos and QR codes (TSP §4.4, §5.11).

const (
	minQRSize     = 128
	maxQRSize     = 1024
	defaultQRSize = 512
	// quietZone is the white border a scanner needs, in modules (ISO 18004).
	quietZone = 4
)

// SearchRateLimits bounds the public routes per IP address (TSP §6.3). A page
// of results shows up to 50 photos, so those have more room.
func SearchRateLimits() RouteLimits {
	return RouteLimits{
		"GET /v1/search/providers":   {Limit: ratelimit.Limit{Name: "search", Capacity: 60, Window: time.Minute}},
		"GET /qr/{file}":             {Limit: ratelimit.Limit{Name: "qr_code", Capacity: 60, Window: time.Minute}},
		"GET /media/{attachment_id}": {Limit: ratelimit.Limit{Name: "media", Capacity: 600, Window: time.Minute}},
	}
}

var categoryLabels = map[string]string{
	"salon": "Salon", "barber": "Barber", "clinic": "Clinic", "tutor": "Tutor", "spa": "Spa", "other": "Other",
}

// ListCategories handles GET /v1/categories.
func (s *Server) ListCategories(w http.ResponseWriter, r *http.Request) {
	type category struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}
	items := make([]category, 0, len(provider.Categories))
	for _, key := range provider.Categories {
		items = append(items, category{Key: key, Label: categoryLabels[key]})
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	s.respond(w, r, http.StatusOK, map[string]any{"items": items}, nil)
}

// SearchProviders handles GET /v1/search/providers.
func (s *Server) SearchProviders(w http.ResponseWriter, r *http.Request, params SearchProvidersParams) {
	if s.search == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	in := usecase.SearchInput{
		Lat: params.Lat, Lng: params.Lng, RadiusKm: usecase.DefaultRadiusKm,
		Category: derefString(params.Category), Name: derefString(params.Q), Service: derefString(params.ServiceQ),
		PriceMaxMinor: params.PriceMaxMinor, LowBandwidth: params.LowBandwidth != nil && *params.LowBandwidth,
		Cursor: cursor, Limit: limit,
	}
	if params.RadiusKm != nil {
		in.RadiusKm = *params.RadiusKm
	}
	if params.RatingMin != nil {
		if in.RatingMin = *params.RatingMin; in.RatingMin == 0 {
			in.RatingMin = -1 // Given, and out of range.
		}
	}
	out, err := s.search.Search(r.Context(), in)
	s.respond(w, r, http.StatusOK, out, err)
}

// SetProviderPhoto handles PUT /v1/providers/{provider_id}/photo.
func (s *Server) SetProviderPhoto(w http.ResponseWriter, r *http.Request, providerID string, _ SetProviderPhotoParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b SetProviderPhotoRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.SetPhoto(r.Context(), c, providerID, derefString(b.AttachmentId))
	s.respond(w, r, http.StatusOK, out, err)
}

// GetMedia handles GET /media/{attachment_id}. The file passes through the API
// because the web app's content security policy allows no other image host.
func (s *Server) GetMedia(w http.ResponseWriter, r *http.Request, attachmentID string) {
	if s.attachments == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return
	}
	contentType, data, err := s.attachments.PublicPhoto(r.Context(), attachmentID)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	// An ID always names the same bytes; a day bounds how long a removed photo
	// stays in caches.
	writeFile(w, contentType, "public, max-age=86400", data)
}

// GetQrCode handles GET /qr/{slug}.png.
func (s *Server) GetQrCode(w http.ResponseWriter, r *http.Request, file string, params GetQrCodeParams) {
	if !s.requireAvailability(w, r) {
		return
	}
	size := defaultQRSize
	if params.Size != nil {
		size = *params.Size
	}
	if size < minQRSize || size > maxQRSize {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"size": "must be between " + strconv.Itoa(minQRSize) + " and " + strconv.Itoa(maxQRSize)},
		}))
		return
	}
	slug, isPNG := strings.CutSuffix(file, ".png")
	if !isPNG {
		WriteError(w, r, s.logger, errs.New(errs.NotFound))
		return
	}
	if _, err := s.availability.GetPublicProvider(r.Context(), slug); err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	data, err := qrPNG(strings.TrimSuffix(s.webBaseURL, "/")+"/p/"+slug, size)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	writeFile(w, "image/png", "public, max-age=86400", data)
}

func qrPNG(content string, size int) ([]byte, error) {
	code, err := qr.Encode(content, qr.M, qr.Auto)
	if err != nil {
		return nil, err
	}
	modules := code.Bounds().Dx()
	side := modules * (size / (modules + 2*quietZone))
	scaled, err := barcode.Scale(code, side, side)
	if err != nil {
		return nil, err
	}
	picture := image.NewGray(image.Rect(0, 0, size, size))
	draw.Draw(picture, picture.Bounds(), image.White, image.Point{}, draw.Src)
	margin := (size - side) / 2
	draw.Draw(picture, image.Rect(margin, margin, margin+side, margin+side), scaled, scaled.Bounds().Min, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, picture); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeFile(w http.ResponseWriter, contentType, cache string, data []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Cache-Control", cache)
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) // #nosec G705 -- a stored JPEG or PNG, served as one
}

// Package storage creates AWS Signature Version 4 pre-signed URLs for the
// S3-compatible object store (MinIO), using only the standard library.
package storage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/schedora/schedora/internal/platform/clock"
)

// DownloadTTL is how long a pre-signed GET URL stays valid (S01-T13).
const DownloadTTL = 5 * time.Minute

// maxTTL is the SigV4 limit for pre-signed URLs.
const maxTTL = 7 * 24 * time.Hour

// Presigner signs URLs for one bucket.
type Presigner struct {
	base      *url.URL
	region    string
	bucket    string
	accessKey string
	secretKey string
	// PathStyle puts the bucket in the path (MinIO) instead of the host name.
	pathStyle bool
	clock     clock.Clock
}

// Options configure a Presigner.
type Options struct {
	PublicURL string // scheme and host browsers use, e.g. https://files.schedora.et
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	// VirtualHosted puts the bucket in the host name; default is path style.
	VirtualHosted bool
}

// NewPresigner validates options and returns a Presigner.
func NewPresigner(o Options, c clock.Clock) (*Presigner, error) {
	u, err := url.Parse(o.PublicURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("storage: invalid public URL %q", o.PublicURL)
	}
	if o.Bucket == "" || o.AccessKey == "" || o.SecretKey == "" {
		return nil, errors.New("storage: bucket, access key and secret key are required")
	}
	region := o.Region
	if region == "" {
		region = "us-east-1"
	}
	return &Presigner{
		base: &url.URL{Scheme: u.Scheme, Host: u.Host}, region: region, bucket: o.Bucket,
		accessKey: o.AccessKey, secretKey: o.SecretKey, pathStyle: !o.VirtualHosted, clock: c,
	}, nil
}

// PresignGet returns a download URL for key valid for DownloadTTL.
func (p *Presigner) PresignGet(key string) (string, error) {
	return p.Presign("GET", key, DownloadTTL)
}

// Presign returns a URL that allows method on key for ttl. An empty key
// addresses the bucket itself (for example PUT to create it).
func (p *Presigner) Presign(method, key string, ttl time.Duration) (string, error) {
	if ttl < time.Second || ttl > maxTTL {
		return "", fmt.Errorf("storage: ttl %s outside 1s..7d", ttl)
	}
	now := p.clock.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	day := now.Format("20060102")
	scope := day + "/" + p.region + "/s3/aws4_request"

	host := p.base.Host
	path := "/" + key
	if p.pathStyle {
		path = "/" + p.bucket
		if key != "" {
			path += "/" + key
		}
	} else {
		host = p.bucket + "." + host
	}
	canonicalURI := encodePath(path)

	query := map[string]string{
		"X-Amz-Algorithm":     "AWS4-HMAC-SHA256",
		"X-Amz-Credential":    p.accessKey + "/" + scope,
		"X-Amz-Date":          amzDate,
		"X-Amz-Expires":       strconv.Itoa(int(ttl / time.Second)),
		"X-Amz-SignedHeaders": "host",
	}
	canonicalQuery := canonicalQueryString(query)

	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI,
		canonicalQuery,
		"host:" + host + "\n",
		"host",
		"UNSIGNED-PAYLOAD",
	}, "\n")
	sum := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(sum[:]),
	}, "\n")

	signingKey := hmacSHA256([]byte("AWS4"+p.secretKey), day)
	signingKey = hmacSHA256(signingKey, p.region)
	signingKey = hmacSHA256(signingKey, "s3")
	signingKey = hmacSHA256(signingKey, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))

	return p.base.Scheme + "://" + host + canonicalURI + "?" + canonicalQuery + "&X-Amz-Signature=" + signature, nil
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func canonicalQueryString(q map[string]string) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = uriEncode(k, true) + "=" + uriEncode(q[k], true)
	}
	return strings.Join(parts, "&")
}

func encodePath(p string) string { return uriEncode(p, false) }

// uriEncode follows the SigV4 rules: unreserved characters stay, everything
// else is %XX in upper case; '/' is kept in paths and encoded in query values.
func uriEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && !encodeSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

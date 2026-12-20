// Package storage hands out presigned POST forms so browsers upload images straight
// to the bucket; the API never proxies file bytes. Resizing is left to the CDN.
package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"

	"reet/backend/internal/config"
)

const (
	MaxImageBytes = 5 << 20
	presignTTL    = 10 * time.Minute
)

var ErrNotConfigured = errors.New("storage not configured")

// AllowedImageTypes maps accepted content types to file extensions.
var AllowedImageTypes = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

type Client struct {
	cfg     config.StorageConfig
	presign *s3.PresignClient
}

// New returns a client; with no bucket configured every Presign call returns ErrNotConfigured.
func New(cfg config.StorageConfig) *Client {
	c := &Client{cfg: cfg}
	if cfg.Bucket == "" {
		return c
	}
	s3c := s3.New(s3.Options{
		Region:      cfg.Region,
		Credentials: credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		BaseEndpoint: func() *string {
			if cfg.Endpoint == "" {
				return nil
			}
			return aws.String(cfg.Endpoint)
		}(),
		UsePathStyle: cfg.Endpoint != "",
	})
	c.presign = s3.NewPresignClient(s3c)
	return c
}

type Upload struct {
	URL       string            `json:"url"`       // POST the form here
	Fields    map[string]string `json:"fields"`    // form fields to send before the file field "file"
	PublicURL string            `json:"publicUrl"` // where the file is served after upload
	MaxBytes  int               `json:"maxBytes"`
}

// PresignImage returns a form that accepts one image of contentType (≤ 5 MB) under folder/.
func (c *Client) PresignImage(ctx context.Context, folder, contentType string) (*Upload, error) {
	if c.presign == nil {
		return nil, ErrNotConfigured
	}
	ext, ok := AllowedImageTypes[contentType]
	if !ok {
		return nil, fmt.Errorf("unsupported content type %q", contentType)
	}
	key := fmt.Sprintf("%s/%s/%s.%s", folder, time.Now().UTC().Format("2006/01"), uuid.NewString(), ext)

	req, err := c.presign.PresignPostObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(c.cfg.Bucket),
		Key:    aws.String(key),
	}, func(o *s3.PresignPostOptions) {
		o.Expires = presignTTL
		o.Conditions = []any{
			[]any{"content-length-range", 1, MaxImageBytes},
			[]any{"eq", "$Content-Type", contentType},
		}
	})
	if err != nil {
		return nil, err
	}
	fields := req.Values
	fields["Content-Type"] = contentType
	return &Upload{
		URL:       req.URL,
		Fields:    fields,
		PublicURL: strings.TrimRight(c.cfg.PublicBaseURL, "/") + "/" + key,
		MaxBytes:  MaxImageBytes,
	}, nil
}

package storage

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"reet/backend/internal/config"
)

func TestPresignImage(t *testing.T) {
	c := New(config.StorageConfig{Bucket: "reet-media", Region: "ap-south-1", AccessKeyID: "AKIDEXAMPLE",
		SecretAccessKey: "secret", PublicBaseURL: "https://cdn.example.com/"})

	up, err := c.PresignImage(context.Background(), "products", "image/webp")
	require.NoError(t, err)
	assert.Contains(t, up.URL, "reet-media")
	key := up.Fields["key"]
	assert.True(t, strings.HasPrefix(key, "products/") && strings.HasSuffix(key, ".webp"), key)
	assert.Equal(t, "https://cdn.example.com/"+key, up.PublicURL)
	assert.Equal(t, "image/webp", up.Fields["Content-Type"])

	policy, err := base64.StdEncoding.DecodeString(up.Fields["policy"])
	require.NoError(t, err)
	assert.Contains(t, string(policy), `"content-length-range",1,5242880`)
	assert.Contains(t, string(policy), `"$Content-Type","image/webp"`)

	_, err = c.PresignImage(context.Background(), "products", "image/gif")
	require.Error(t, err)
	_, err = New(config.StorageConfig{}).PresignImage(context.Background(), "products", "image/png")
	assert.ErrorIs(t, err, ErrNotConfigured)
}

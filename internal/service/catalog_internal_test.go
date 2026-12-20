package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"reet/backend/internal/model"
)

func TestParseRupees(t *testing.T) {
	for in, want := range map[string]int64{"1499": 149900, "1,499": 149900, "₹1499.5": 149950, "1499.05": 149905, "0.99": 99} {
		got, ok := parseRupees(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "-10", "12.345", "abc", "1e3", "99999999"} {
		_, ok := parseRupees(in)
		assert.False(t, ok, in)
	}
}

func TestDiscountPct(t *testing.T) {
	assert.Equal(t, 25, model.DiscountPct(199900, 149900)) // 25.01%
	assert.Equal(t, 35, model.DiscountPct(199900, 129900)) // 35.02%
	assert.Equal(t, 50, model.DiscountPct(999, 499))       // 50.05%
	assert.Equal(t, 0, model.DiscountPct(1000, 1000))
}

func TestProductProblemsReservedSlug(t *testing.T) {
	slugErr := func(slug string) bool {
		for _, fe := range productProblems(&model.Product{Name: "Kurta", Slug: slug}, nil, nil) {
			if fe.Field == "slug" {
				return true
			}
		}
		return false
	}
	assert.True(t, slugErr("facets"), "would be hidden by GET /products/facets")
	assert.False(t, slugErr("facets-kurta"))
}

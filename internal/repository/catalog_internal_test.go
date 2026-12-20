package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"reet/backend/internal/model"
)

func TestSearchTSQuery(t *testing.T) {
	assert.Equal(t, "(kurti:* | kurta:*) & (cotton:*)", searchTSQuery("Kurti, cotton!"))
	assert.Equal(t, "(red:*)", searchTSQuery("a red ' & | !"), "operators and 1-letter words dropped")
	assert.Equal(t, "", searchTSQuery("  ' : "))
}

func TestSortSizes(t *testing.T) {
	vals := []model.FacetValue{{Value: "XL"}, {Value: "Free Size"}, {Value: "32"}, {Value: "S"}, {Value: "28"}, {Value: "M"}}
	sortSizes(vals)
	var got []string
	for _, v := range vals {
		got = append(got, v.Value)
	}
	assert.Equal(t, []string{"S", "M", "XL", "Free Size", "28", "32"}, got)
}

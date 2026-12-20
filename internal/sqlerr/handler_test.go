package sqlerr

import "testing"

func TestGenerateErrorCode(t *testing.T) {
	for table, want := range map[string]string{
		"categories":       "CATEGORY_ALREADY_EXISTS",
		"addresses":        "ADDRESS_ALREADY_EXISTS",
		"product_variants": "PRODUCT_VARIANT_ALREADY_EXISTS",
		"settings":         "SETTING_ALREADY_EXISTS",
		"":                 "RECORD_ALREADY_EXISTS",
	} {
		if got := generateErrorCode(table, UniqueViolation); got != want {
			t.Errorf("%q: got %s, want %s", table, got, want)
		}
	}
	if got := getEntityName("categories", ""); got != "Category" {
		t.Errorf("entity: got %s", got)
	}
}

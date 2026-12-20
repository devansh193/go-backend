package e2e_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type card struct {
	Name        string   `json:"name"`
	Slug        string   `json:"slug"`
	PricePaise  int64    `json:"pricePaise"`
	DiscountPct int      `json:"discountPct"`
	Colors      []string `json:"colors"`
	InStock     bool     `json:"inStock"`
}

type cardPage struct {
	Data  []card `json:"data"`
	Total int    `json:"total"`
}

type adminVariant struct {
	ID         string `json:"id"`
	SKU        string `json:"sku"`
	Size       string `json:"size"`
	Stock      int    `json:"stock"`
	PricePaise int64  `json:"pricePaise"`
	IsActive   bool   `json:"isActive"`
}

type adminProduct struct {
	ID       string         `json:"id"`
	Slug     string         `json:"slug"`
	Variants []adminVariant `json:"variants"`
}

func (a *app) post(path, tok string, body any) *httptest.ResponseRecorder {
	return a.do(call{method: http.MethodPost, path: path, token: tok, body: body})
}

func (a *app) cards(t *testing.T, query string) cardPage {
	t.Helper()
	rec := a.do(call{method: http.MethodGet, path: "/api/v1/products?" + query})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return decode[cardPage](t, rec)
}

func names(p cardPage) []string {
	out := []string{}
	for _, c := range p.Data {
		out = append(out, c.Name)
	}
	return out
}

func TestCatalog(t *testing.T) {
	a := newApp(t)
	tok := a.staffToken("catalog_manager")

	customer, _ := a.login(randomPhone())
	rec := a.do(call{method: http.MethodGet, path: "/api/v1/admin/categories", token: customer.AccessToken})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	opsTok := a.staffToken("order_ops")
	rec = a.do(call{method: http.MethodPost, path: "/api/v1/admin/categories", token: opsTok, body: map[string]any{"name": "Nope"}})
	assert.Equal(t, http.StatusForbidden, rec.Code, "order_ops can't edit the catalog")

	// Categories: Women > Kurtas, Women > Sarees. Slugs come from names.
	rec = a.post("/api/v1/admin/categories", tok, map[string]any{"name": "Women"})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	women := decode[map[string]any](t, rec)
	assert.Equal(t, "women", women["slug"])
	rec = a.post("/api/v1/admin/categories", tok, map[string]any{"name": "Kurtas", "parentId": women["id"]})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	kurtas := decode[map[string]any](t, rec)
	rec = a.post("/api/v1/admin/categories", tok, map[string]any{"name": "Sarees", "parentId": women["id"], "position": 2})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	sarees := decode[map[string]any](t, rec)

	rec = a.do(call{method: http.MethodPut, path: "/api/v1/admin/categories/" + women["id"].(string), token: tok,
		body: map[string]any{"name": "Women", "parentId": kurtas["id"]}})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "CATEGORY_LOOP", decode[errBody](t, rec).Code)

	rec = a.post("/api/v1/admin/size-charts", tok, map[string]any{"name": "Kurta regular",
		"chart": map[string]any{"columns": []string{"Size", "Bust (in)"}, "rows": [][]string{{"S", "34"}, {"M", "36"}}}})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	chart := decode[map[string]any](t, rec)
	rec = a.post("/api/v1/admin/size-charts", tok, map[string]any{"name": "Broken",
		"chart": map[string]any{"columns": []string{"Size", "Bust"}, "rows": [][]string{{"S"}}}})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	kurti := map[string]any{
		"name": "Indigo Cotton Kurti", "categoryId": kurtas["id"], "sizeChartId": chart["id"], "hsnCode": "6204",
		"status": "active", "description": "Hand block printed",
		"attributes": map[string]any{"Fabric": []string{"Cotton"}, "occasion": []string{"casual", "festive"}},
		"variants": []map[string]any{
			{"sku": "KUR-IND-S", "size": "S", "color": "Indigo", "mrpPaise": 199900, "pricePaise": 149900, "stock": 3},
			{"sku": "KUR-IND-M", "size": "M", "color": "Indigo", "mrpPaise": 199900, "pricePaise": 149900, "stock": 0},
			{"sku": "KUR-RED-S", "size": "S", "color": "Red", "mrpPaise": 199900, "pricePaise": 129900, "stock": 10},
		},
		"images": []map[string]any{{"url": "https://cdn.example.com/k1.jpg"}, {"url": "https://cdn.example.com/k2.jpg", "color": "Red"}},
	}
	rec = a.post("/api/v1/admin/products", tok, kurti)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	kp := decode[adminProduct](t, rec)
	assert.Equal(t, "indigo-cotton-kurti", kp.Slug)
	require.Len(t, kp.Variants, 3)

	rec = a.post("/api/v1/admin/products", tok, map[string]any{
		"name": "Banarasi Silk Saree", "categoryId": sarees["id"], "hsnCode": "5007", "status": "active",
		"attributes": map[string]any{"fabric": []string{"silk"}, "occasion": []string{"wedding"}},
		"variants":   []map[string]any{{"sku": "SAR-BAN-RED", "size": "Free Size", "color": "Red", "mrpPaise": 999900, "pricePaise": 799900, "stock": 5}},
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	rec = a.post("/api/v1/admin/products", tok, map[string]any{
		"name": "Unreleased Kurta", "categoryId": kurtas["id"], "hsnCode": "6204",
		"variants": []map[string]any{{"sku": "KUR-NEW-S", "size": "S", "color": "Green", "mrpPaise": 100000, "pricePaise": 90000}},
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	draft := decode[adminProduct](t, rec)

	// Business rules.
	rec = a.post("/api/v1/admin/products", tok, map[string]any{
		"name": "Bad Price", "categoryId": kurtas["id"], "hsnCode": "6204",
		"variants": []map[string]any{{"sku": "BAD-1", "size": "S", "color": "Red", "mrpPaise": 1000, "pricePaise": 2000}},
	})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "variants[0].pricePaise")
	rec = a.post("/api/v1/admin/products", tok, map[string]any{
		"name": "Stolen Sku", "categoryId": kurtas["id"], "hsnCode": "6204",
		"variants": []map[string]any{{"sku": "KUR-IND-S", "size": "S", "color": "Red", "mrpPaise": 1000, "pricePaise": 900}},
	})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "SKU_TAKEN", decode[errBody](t, rec).Code)

	// Storefront tree and listing.
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/categories"})
	require.Equal(t, http.StatusOK, rec.Code)
	tree := decode[dataList](t, rec).Data
	require.Len(t, tree, 1)
	assert.Len(t, tree[0]["children"], 2)

	assert.ElementsMatch(t, []string{"Indigo Cotton Kurti", "Banarasi Silk Saree"}, names(a.cards(t, "category=women")),
		"subcategories included, drafts hidden")
	assert.Equal(t, []string{"Indigo Cotton Kurti"}, names(a.cards(t, "category=kurtas")))
	assert.Equal(t, []string{"Indigo Cotton Kurti"}, names(a.cards(t, "q=kurta")), "Hinglish synonym")
	assert.Equal(t, []string{"Banarasi Silk Saree"}, names(a.cards(t, "q=sari")))
	assert.Equal(t, []string{"Indigo Cotton Kurti"}, names(a.cards(t, "q=kurtii")), "typo")
	assert.Empty(t, names(a.cards(t, "size=M&inStock=true")), "M exists only out of stock")
	assert.Equal(t, []string{"Indigo Cotton Kurti", "Banarasi Silk Saree"}, names(a.cards(t, "color=Red&sort=price_asc")))
	assert.Equal(t, []string{"Banarasi Silk Saree"}, names(a.cards(t, url.Values{"attr[fabric]": {"silk"}}.Encode())))
	assert.Equal(t, []string{"Indigo Cotton Kurti"}, names(a.cards(t, "minDiscount=25")))

	page := a.cards(t, "color=Red&sort=price_asc")
	assert.Equal(t, 2, page.Total)
	assert.Equal(t, int64(129900), page.Data[0].PricePaise, "cheapest matching variant")
	assert.Equal(t, 35, page.Data[0].DiscountPct)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/products/facets?category=women"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	facets := decode[struct {
		Sizes []struct {
			Value string `json:"value"`
		} `json:"sizes"`
		Attributes    map[string][]map[string]any `json:"attributes"`
		MinPricePaise int64                       `json:"minPricePaise"`
		MaxPricePaise int64                       `json:"maxPricePaise"`
	}](t, rec)
	var sizes []string
	for _, s := range facets.Sizes {
		sizes = append(sizes, s.Value)
	}
	assert.Equal(t, []string{"S", "M", "Free Size"}, sizes)
	assert.Len(t, facets.Attributes["fabric"], 2, "attribute keys and values are lower-cased")
	assert.Equal(t, int64(129900), facets.MinPricePaise)
	assert.Equal(t, int64(799900), facets.MaxPricePaise)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/products/indigo-cotton-kurti"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	pdp := decode[struct {
		Breadcrumbs []map[string]string `json:"breadcrumbs"`
		Variants    []struct {
			SKU      string `json:"sku"`
			InStock  bool   `json:"inStock"`
			OnlyLeft *int   `json:"onlyLeft"`
			Stock    *int   `json:"stock"`
		} `json:"variants"`
		Images    []any          `json:"images"`
		SizeChart map[string]any `json:"sizeChart"`
	}](t, rec)
	assert.Equal(t, "women", pdp.Breadcrumbs[0]["slug"])
	assert.Equal(t, "kurtas", pdp.Breadcrumbs[1]["slug"])
	require.Len(t, pdp.Variants, 3)
	assert.Equal(t, 3, *pdp.Variants[0].OnlyLeft)
	assert.Nil(t, pdp.Variants[0].Stock, "exact stock is not exposed")
	assert.False(t, pdp.Variants[1].InStock)
	assert.Len(t, pdp.Images, 2)
	assert.NotNil(t, pdp.SizeChart)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/products/" + draft.Slug})
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/search/suggest?q=kur"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "indigo-cotton-kurti")
	assert.Contains(t, rec.Body.String(), `"type":"category"`)

	// Editing drops M (deactivated, kept for old carts) and must not overwrite live stock.
	kurti["variants"] = []map[string]any{
		{"sku": "KUR-IND-S", "size": "S", "color": "Indigo", "mrpPaise": 199900, "pricePaise": 139900, "stock": 100},
		{"sku": "KUR-RED-S", "size": "S", "color": "Red", "mrpPaise": 199900, "pricePaise": 129900, "stock": 100},
	}
	rec = a.do(call{method: http.MethodPut, path: "/api/v1/admin/products/" + kp.ID, token: tok, body: kurti})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	kp = decode[adminProduct](t, rec)
	bySKU := map[string]adminVariant{}
	for _, v := range kp.Variants {
		bySKU[v.SKU] = v
	}
	assert.Equal(t, 3, bySKU["KUR-IND-S"].Stock)
	assert.Equal(t, int64(139900), bySKU["KUR-IND-S"].PricePaise)
	assert.False(t, bySKU["KUR-IND-M"].IsActive)

	// Stock adjustments.
	stockPath := "/api/v1/admin/variants/" + bySKU["KUR-IND-S"].ID + "/stock"
	rec = a.do(call{method: http.MethodPatch, path: stockPath, token: tok, body: map[string]any{"delta": -5}})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "STOCK_NEGATIVE", decode[errBody](t, rec).Code)
	rec = a.do(call{method: http.MethodPatch, path: stockPath, token: tok, body: map[string]any{"delta": -1}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 2, decode[adminVariant](t, rec).Stock)
	rec = a.do(call{method: http.MethodPatch, path: stockPath, token: tok, body: map[string]any{"delta": 1, "stock": 4}})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/inventory/low-stock?threshold=2", token: tok})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "KUR-IND-S")
	assert.NotContains(t, rec.Body.String(), "KUR-RED-S")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/products?q=KUR-RED&status=active", token: tok})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"totalStock":12`)

	rec = a.do(call{method: http.MethodDelete, path: "/api/v1/admin/categories/" + kurtas["id"].(string), token: tok})
	assert.Equal(t, http.StatusConflict, rec.Code)

	rec = a.post("/api/v1/admin/uploads/presign", tok, map[string]any{"contentType": "image/jpeg", "folder": "products"})
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "no bucket configured in tests")
}

func TestProductCSVImport(t *testing.T) {
	a := newApp(t)
	tok := a.staffToken("catalog_manager")
	rec := a.post("/api/v1/admin/categories", tok, map[string]any{"name": "Kurta Sets"})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	// Excel-style: BOM, rupees with commas, attr: columns, a blank line.
	csv := "\xef\xbb\xbfname,category,hsn_code,status,sku,size,color,mrp,price,stock,images,attr:fabric,attr:occasion\n" +
		"Mulmul Anarkali Set,kurta-sets,6204,active,AN-PNK-S,S,Pink,\"2,499\",1999,4,https://cdn.example.com/a.jpg,mulmul,festive|haldi\n" +
		",,,,,,,,,,,,\n" +
		"Mulmul Anarkali Set,,,,AN-PNK-M,M,Pink,2499,1999.50,6,https://cdn.example.com/a.jpg|https://cdn.example.com/b.jpg,,\n"
	rec = a.upload("/api/v1/admin/products/import", tok, csv)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"products":1,"variants":2}`, rec.Body.String())

	page := a.cards(t, "q=anarkli")
	require.Equal(t, []string{"Mulmul Anarkali Set"}, names(page))
	assert.Equal(t, int64(199900), page.Data[0].PricePaise)

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/products/mulmul-anarkali-set"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"haldi"`)
	assert.Contains(t, rec.Body.String(), `"pricePaise":199950`)
	assert.Equal(t, 2, len(decode[struct {
		Images []any `json:"images"`
	}](t, rec).Images), "image URLs deduped")

	// Stock-only sheet: stock replaced, blank status keeps the product live.
	rec = a.upload("/api/v1/admin/products/import", tok,
		"name,category,hsn_code,sku,size,color,mrp,price,stock\nMulmul Anarkali Set,kurta-sets,6204,AN-PNK-S,S,Pink,2499,1999,0\n")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, []string{"Mulmul Anarkali Set"}, names(a.cards(t, "q=anarkali")))
	assert.Empty(t, names(a.cards(t, "q=anarkali&size=S&inStock=true")))

	// Any bad row rejects the whole sheet and reports line numbers.
	rec = a.upload("/api/v1/admin/products/import", tok,
		"name,category,hsn_code,sku,size,color,mrp,price,stock\n"+
			"Good Kurta,kurta-sets,6204,GK-S,S,Blue,1000,900,1\n"+
			"Bad Kurta,no-such-cat,6204,BK-S,S,Blue,1000,1900,1\n")
	require.Equal(t, http.StatusBadRequest, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, `"line 3"`)
	assert.Contains(t, body, "no-such-cat")
	assert.Contains(t, body, "price can't be above MRP")
	assert.Empty(t, names(a.cards(t, "q=good")), "nothing written")

	rec = a.upload("/api/v1/admin/products/import", tok, "name,sku\nX,Y\n")
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "missing columns")

	// A SKU owned by another product rolls the whole import back.
	rec = a.upload("/api/v1/admin/products/import", tok,
		"name,category,hsn_code,status,sku,size,color,mrp,price,stock\n"+
			"Fresh Kurta,kurta-sets,6204,active,FK-S,S,Blue,1000,900,1\n"+
			"Thief Kurta,kurta-sets,6204,active,AN-PNK-M,M,Blue,1000,900,1\n")
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Empty(t, names(a.cards(t, "q=fresh")))
}

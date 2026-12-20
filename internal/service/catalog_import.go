package service

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/validation"
)

// ImportColumns documents the product CSV. One row per variant; rows with the same slug (or,
// without a slug column, the same name) form one product, whose details come from its first row.
//
//	required: name, category (slug), hsn_code, sku, size, color, mrp, price (rupees), stock
//	optional: slug, status, description, size_chart (name), care, set_contents, country_of_origin,
//	          returnable (yes/no), weight_g, images (URLs separated by |, tagged with the row's colour),
//	          attr:<key> columns such as attr:fabric with values separated by | (e.g. "festive|wedding")
//
// Stock in the sheet replaces stock in the shop. Blank status keeps an existing product's status
// (new products start as draft). Variants missing from the sheet are left alone.
var importRequired = []string{"name", "category", "hsn_code", "sku", "size", "color", "mrp", "price", "stock"}

const maxImportErrors = 100

type ImportResult struct {
	Products int `json:"products"`
	Variants int `json:"variants"`
}

type importGroup struct {
	line     int
	product  model.Product
	variants []model.Variant
	lines    []int
	images   []model.ProductImage
	seenURL  map[string]bool
}

// ImportProducts validates the whole sheet first and writes nothing if any row is wrong.
func (s *CatalogService) ImportProducts(ctx context.Context, r io.Reader) (*ImportResult, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, errs.BadRequest("CSV_INVALID", "Could not read CSV: "+err.Error())
	}
	if len(rows) < 2 {
		return nil, errs.BadRequest("CSV_EMPTY", "CSV needs a header and at least one row")
	}
	col := map[string]int{}
	attrCols := map[string]int{}
	for i, h := range rows[0] {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\xef\xbb\xbf"))) // Excel adds a BOM
		if key, ok := strings.CutPrefix(h, "attr:"); ok {
			attrCols[strings.TrimSpace(key)] = i
		} else {
			col[h] = i
		}
	}
	var missing []string
	for _, need := range importRequired {
		if _, ok := col[need]; !ok {
			missing = append(missing, need)
		}
	}
	if len(missing) > 0 {
		return nil, errs.BadRequest("CSV_HEADER", "CSV is missing columns: "+strings.Join(missing, ", "))
	}

	cats, err := s.repo.ListCategories(ctx, false)
	if err != nil {
		return nil, err
	}
	catBySlug := map[string]uuid.UUID{}
	for _, c := range cats {
		catBySlug[c.Slug] = c.ID
	}
	charts, err := s.repo.ListSizeCharts(ctx)
	if err != nil {
		return nil, err
	}
	chartByName := map[string]uuid.UUID{}
	for _, c := range charts {
		chartByName[strings.ToLower(c.Name)] = c.ID
	}

	var problems []errs.FieldError
	bad := func(line int, msg string) {
		problems = append(problems, errs.FieldError{Field: "line " + strconv.Itoa(line), Error: msg})
	}
	get := func(row []string, name string) string {
		if i, ok := col[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}

	groups := map[string]*importGroup{}
	var order []string
	skuLine := map[string]int{}

	for i, row := range rows[1:] {
		line := i + 2
		if strings.TrimSpace(strings.Join(row, "")) == "" {
			continue
		}
		slug := get(row, "slug")
		if slug == "" {
			slug = validation.Slugify(get(row, "name"))
		}
		if slug == "" {
			bad(line, "needs a name with English letters, or a slug")
			continue
		}

		g := groups[slug]
		if g == nil {
			g = &importGroup{line: line, seenURL: map[string]bool{}}
			p := &g.product
			p.Name, p.Slug, p.HSNCode = get(row, "name"), slug, get(row, "hsn_code")
			p.Status = strings.ToLower(get(row, "status"))
			p.Description = get(row, "description")
			p.CountryOfOrigin = get(row, "country_of_origin")
			p.IsReturnable = true
			if v := get(row, "returnable"); v != "" {
				var ok bool
				if p.IsReturnable, ok = parseBool(v); !ok {
					bad(line, "returnable must be yes or no")
				}
			}
			if v := get(row, "care"); v != "" {
				p.Care = &v
			}
			if v := get(row, "set_contents"); v != "" {
				p.SetContents = &v
			}
			if id, ok := catBySlug[get(row, "category")]; ok {
				p.CategoryID = id
			} else {
				bad(line, fmt.Sprintf("unknown category %q (use the category slug)", get(row, "category")))
			}
			if name := get(row, "size_chart"); name != "" {
				if id, ok := chartByName[strings.ToLower(name)]; ok {
					p.SizeChartID = &id
				} else {
					bad(line, fmt.Sprintf("unknown size chart %q", name))
				}
			}
			p.Attributes = map[string][]string{}
			for key, ci := range attrCols {
				if ci < len(row) && strings.TrimSpace(row[ci]) != "" {
					p.Attributes[key] = strings.Split(row[ci], "|")
				}
			}
			groups[slug] = g
			order = append(order, slug)
		}

		v := model.Variant{SKU: get(row, "sku"), Size: get(row, "size"), Color: get(row, "color"), IsActive: true}
		if prev, dup := skuLine[v.SKU]; dup && v.SKU != "" {
			bad(line, fmt.Sprintf("SKU %s is also on line %d", v.SKU, prev))
		}
		skuLine[v.SKU] = line
		var ok bool
		if v.MRPPaise, ok = parseRupees(get(row, "mrp")); !ok {
			bad(line, "mrp must be an amount in rupees, e.g. 1499 or 1499.50")
		}
		if v.PricePaise, ok = parseRupees(get(row, "price")); !ok {
			bad(line, "price must be an amount in rupees, e.g. 1299")
		}
		if v.Stock, ok = parseCount(get(row, "stock")); !ok {
			bad(line, "stock must be a whole number")
		}
		if w := get(row, "weight_g"); w != "" {
			if v.WeightG, ok = parseCount(w); !ok {
				bad(line, "weight_g must be a whole number of grams")
			}
		}
		g.variants = append(g.variants, v)
		g.lines = append(g.lines, line)

		for _, u := range strings.Split(get(row, "images"), "|") {
			if u = strings.TrimSpace(u); u != "" && !g.seenURL[u] {
				g.seenURL[u] = true
				color := v.Color
				g.images = append(g.images, model.ProductImage{URL: u, Color: &color})
			}
		}
		if len(problems) >= maxImportErrors {
			break
		}
	}

	for _, slug := range order {
		g := groups[slug]
		normalizeProduct(&g.product, g.variants, g.images)
		for _, fe := range productProblems(&g.product, g.variants, g.images) {
			line := g.line
			if n, err := fmt.Sscanf(fe.Field, "variants[%d]", &line); n == 1 && err == nil {
				line = g.lines[line]
			}
			bad(line, fe.Field+": "+fe.Error)
		}
	}
	if len(problems) > 0 {
		if len(problems) > maxImportErrors {
			problems = problems[:maxImportErrors]
		}
		code := "IMPORT_INVALID"
		return nil, errs.NewBadRequestError("Nothing was imported. Fix these rows and upload again", true, &code, problems, nil)
	}

	res := &ImportResult{}
	err = pgx.BeginFunc(ctx, s.server.DB.Pool, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		ids := make([]uuid.UUID, 0, len(order))
		for _, slug := range order {
			g := groups[slug]
			id, err := repo.UpsertProductBySlug(ctx, &g.product)
			if err != nil {
				return err
			}
			ids = append(ids, id)
			for i := range g.variants {
				ok, err := repo.UpsertVariant(ctx, id, &g.variants[i], true)
				if err != nil {
					return err
				}
				if !ok {
					return errs.NewConflictError("SKU_TAKEN",
						fmt.Sprintf("Line %d: SKU %s already belongs to another product", g.lines[i], g.variants[i].SKU))
				}
				res.Variants++
			}
			if len(g.images) > 0 {
				if err := repo.ReplaceImages(ctx, id, g.images); err != nil {
					return err
				}
			}
		}
		empty, err := repo.SlugsWithoutActiveVariant(ctx, ids)
		if err != nil {
			return err
		}
		if len(empty) > 0 {
			return errs.BadRequest("IMPORT_INVALID", "These active products would have no active variants: "+strings.Join(empty, ", "))
		}
		res.Products = len(ids)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

var rupeesRegex = regexp.MustCompile(`^([0-9]{1,7})(?:\.([0-9]{1,2}))?$`)

// parseRupees reads "1,499", "₹1499.5" or "1499.50" as paise without floating point.
func parseRupees(s string) (int64, bool) {
	s = strings.NewReplacer(",", "", "₹", "", " ", "").Replace(s)
	m := rupeesRegex.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	rupees, _ := strconv.ParseInt(m[1], 10, 64)
	frac := m[2]
	for len(frac) < 2 {
		frac += "0"
	}
	paise, _ := strconv.ParseInt(frac, 10, 64)
	return rupees*100 + paise, true
}

func parseCount(s string) (int, bool) {
	n, err := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
	return n, err == nil && n >= 0
}

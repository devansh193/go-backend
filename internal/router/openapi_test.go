package router

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"reet/backend/internal/errs"
	"reet/backend/internal/handler"
	"reet/backend/internal/model"
	"reet/backend/internal/service"
	"reet/backend/internal/validation"
)

// The spec is generated from this package's route registrations (parsed from source) and the
// Go types of each handler (by reflection), with doc comments as summaries and descriptions.
// After changing routes, handlers or their types, regenerate it:
//
//	go test ./internal/router -run TestOpenAPISpec -update

var updateSpec = flag.Bool("update", false, "rewrite static/openapi.json")

const specFile = "../../static/openapi.json"

func TestOpenAPISpec(t *testing.T) {
	spec, err := buildSpec()
	require.NoError(t, err)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	require.NoError(t, enc.Encode(spec))

	if *updateSpec {
		require.NoError(t, os.WriteFile(specFile, buf.Bytes(), 0o644))
		return
	}
	want, err := os.ReadFile(specFile)
	require.NoError(t, err)
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatal("static/openapi.json is out of date. Run: go test ./internal/router -run TestOpenAPISpec -update")
	}
}

const apiIntro = `API for Reet, a women's clothing store that sells only in India.

- **Money** is integer paise everywhere: ₹899 is ` + "`89900`" + `. GST rates are basis points (500 = 5%).
- **Login** is phone OTP. Send the access token (15 minutes) as ` + "`Authorization: Bearer <token>`" + `. ` +
	`The refresh token lives in the httpOnly cookie ` + "`reet_refresh`" + ` (path ` + "`/api/v1/auth`" + `); ` +
	`call ` + "`POST /api/v1/auth/refresh`" + ` for a new access token.
- **Staff** finish login with an authenticator code (TOTP). Every ` + "`/api/v1/admin`" + ` route needs that, plus the roles listed on it.
- **Errors** are JSON with a stable machine-readable ` + "`code`" + ` (e.g. ` + "`OUT_OF_STOCK`" + `), a ` + "`message`" + ` to show, and per-field ` + "`errors`" + ` on validation failures.
- In the ` + "`local`" + ` environment OTPs are printed to the server log instead of being sent.`

// rolesByName resolves the role lists passed to RequireRole in the route files.
var rolesByName = map[string][]string{
	"rolesSuper":       rolesSuper,
	"rolesManagers":    rolesManagers,
	"rolesOrders":      rolesOrders,
	"rolesCatalog":     rolesCatalog,
	"rolesCustomers":   rolesCustomers,
	"model.StaffRoles": model.StaffRoles,
}

// rawHandlers are plain echo handlers (no handler.Handle wrapper), so their types are listed here.
var rawHandlers = map[string]struct {
	multipart bool
	response  any
	skip      bool
}{
	"ImportProducts":     {multipart: true, response: service.ImportResult{}},
	"ImportPincodeFlags": {multipart: true, response: service.FlagImportResult{}},
	"CheckHealth":        {response: map[string]any{}},
	"ServeOpenAPIUI":     {skip: true},
}

var statusCodes = map[string]int{
	"StatusOK": http.StatusOK, "StatusCreated": http.StatusCreated, "StatusNoContent": http.StatusNoContent,
}

// Tags in display order, by route file: public tag, admin tag.
var fileTags = map[string][2]string{
	"system.go":    {"System", "System"},
	"auth.go":      {"Auth", "Auth"},
	"user.go":      {"Account", "Admin: users & pincodes"},
	"catalog.go":   {"Catalog", "Admin: catalog"},
	"shop.go":      {"Shop", "Admin: coupons & settings"},
	"order.go":     {"Orders", "Admin: orders"},
	"return.go":    {"Returns", "Admin: returns"},
	"review.go":    {"Reviews & stock alerts", "Admin: reviews"},
	"content.go":   {"Content", "Admin: content"},
	"grievance.go": {"Grievances", "Admin: grievances"},
	"report.go":    {"Admin: reports & exports", "Admin: reports & exports"},
	"customer.go":  {"Admin: customers", "Admin: customers"},
}

var tagOrder = []string{
	"System", "Auth", "Account", "Catalog", "Shop", "Orders", "Returns", "Reviews & stock alerts", "Content", "Grievances",
	"Admin: users & pincodes", "Admin: catalog", "Admin: coupons & settings", "Admin: orders", "Admin: returns",
	"Admin: reviews", "Admin: content", "Admin: grievances", "Admin: customers", "Admin: reports & exports",
}

type route struct {
	file, method, path string
	field, fn          string // handler.Handlers field and method, e.g. Orders, Place
	kind               string // json, nocontent, file, raw
	status             int
	contentType        string
	auth, admin        bool
	roles              []string
	rateLimit          string
}

type group struct {
	prefix      string
	auth, admin bool
	roles       []string
}

type mwInfo struct {
	auth      bool
	roles     []string
	rateLimit string
}

func (g group) with(m mwInfo) group {
	g.auth = g.auth || m.auth
	if m.roles != nil {
		g.roles = m.roles
	}
	return g
}

// parseRoutes reads every route registration in this package's source.
func parseRoutes() ([]route, error) {
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	consts := map[string]string{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.CONST {
				for _, s := range gd.Specs {
					vs := s.(*ast.ValueSpec)
					for i, n := range vs.Names {
						if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							consts[n.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
		}
	}

	var routes []route
	var perr error
	fail := func(n ast.Node, format string, args ...any) {
		if perr == nil {
			perr = fmt.Errorf("%s: %s", fset.Position(n.Pos()), fmt.Sprintf(format, args...))
		}
	}

	for _, f := range files {
		file := filepath.Base(fset.Position(f.Pos()).Filename)
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			groups := map[string]group{}
			mws := map[string]mwInfo{}
			hvars := map[string]string{}
			for _, p := range fd.Type.Params.List {
				if se, ok := p.Type.(*ast.StarExpr); ok && exprString(se.X) == "echo.Echo" {
					for _, n := range p.Names {
						groups[n.Name] = group{}
					}
				}
			}

			groupOf := func(e ast.Expr) (group, bool) {
				switch exprString(e) {
				case "r.API":
					return group{prefix: "/api/v1"}, true
				case "r.Admin":
					return group{prefix: "/api/v1/admin", auth: true, admin: true}, true
				}
				if id, ok := e.(*ast.Ident); ok {
					g, ok := groups[id.Name]
					return g, ok
				}
				return group{}, false
			}
			mwOf := func(e ast.Expr) (mwInfo, bool) {
				switch x := e.(type) {
				case *ast.Ident:
					m, ok := mws[x.Name]
					if !ok {
						fail(x, "unknown middleware variable %s", x.Name)
					}
					return m, ok
				case *ast.SelectorExpr:
					if x.Sel.Name == "RequireAuth" {
						return mwInfo{auth: true}, true
					}
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok {
						return mwInfo{}, false
					}
					switch sel.Sel.Name {
					case "RequireRole":
						roles, ok := rolesByName[exprString(x.Args[0])]
						if !ok || x.Ellipsis == token.NoPos {
							fail(x, "unknown roles %s: add it to rolesByName", exprString(x.Args[0]))
						}
						return mwInfo{roles: roles}, true
					case "PerIP":
						if exprString(x.Args[2]) == "time.Hour" {
							return mwInfo{rateLimit: exprString(x.Args[1]) + " per hour per IP"}, true
						}
						fail(x, "describe this rate limit window in parseRoutes")
					}
				}
				return mwInfo{}, false
			}

			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch s := n.(type) {
				case *ast.AssignStmt:
					if len(s.Lhs) != len(s.Rhs) {
						return true
					}
					for i, l := range s.Lhs {
						id, ok := l.(*ast.Ident)
						if !ok {
							continue
						}
						rhs := s.Rhs[i]
						if sel, ok := rhs.(*ast.SelectorExpr); ok && exprString(sel.X) == "r.H" {
							hvars[id.Name] = sel.Sel.Name
						} else if g, ok := groupOf(rhs); ok {
							groups[id.Name] = g
						} else if call, ok := rhs.(*ast.CallExpr); ok && isSelector(call.Fun, "Group") {
							base, ok := groupOf(call.Fun.(*ast.SelectorExpr).X)
							if !ok {
								continue
							}
							g := base
							g.prefix += stringLit(call.Args[0])
							for _, a := range call.Args[1:] {
								if m, ok := mwOf(a); ok {
									g = g.with(m)
								}
							}
							groups[id.Name] = g
						} else if m, ok := mwOf(rhs); ok {
							mws[id.Name] = m
						}
					}
				case *ast.CallExpr:
					sel, ok := s.Fun.(*ast.SelectorExpr)
					if !ok || !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, sel.Sel.Name) {
						return true
					}
					g, ok := groupOf(sel.X)
					if !ok {
						return true
					}
					rt := route{file: file, method: sel.Sel.Name, path: g.prefix + stringLit(s.Args[0])}
					for _, a := range s.Args[2:] {
						if m, ok := mwOf(a); ok {
							g = g.with(m)
							if m.rateLimit != "" {
								rt.rateLimit = m.rateLimit
							}
						}
					}
					rt.auth, rt.admin, rt.roles = g.auth, g.admin, g.roles

					switch h := s.Args[1].(type) {
					case *ast.CallExpr: // handler.Handle(h.Handler, h.Place, http.StatusCreated, &Req{}, ...)
						wrapper := exprString(h.Fun)
						m, ok := h.Args[1].(*ast.SelectorExpr)
						if !ok {
							fail(h, "handler method expected")
							return false
						}
						rt.field, rt.fn = hvars[exprString(m.X)], m.Sel.Name
						rt.status, ok = statusCodes[strings.TrimPrefix(exprString(h.Args[2]), "http.")]
						if !ok {
							fail(h.Args[2], "add %s to statusCodes", exprString(h.Args[2]))
						}
						switch wrapper {
						case "handler.Handle":
							rt.kind = "json"
						case "handler.HandleNoContent":
							rt.kind = "nocontent"
						case "handler.HandleFile":
							rt.kind = "file"
							rt.contentType = stringLit(h.Args[5])
							if id, ok := h.Args[5].(*ast.Ident); ok {
								rt.contentType = consts[id.Name]
							}
						default:
							fail(h, "unknown handler wrapper %s", wrapper)
						}
					case *ast.SelectorExpr: // h.ImportProducts or h.Health.CheckHealth
						rt.kind, rt.fn = "raw", h.Sel.Name
						if inner, ok := h.X.(*ast.SelectorExpr); ok {
							rt.field = inner.Sel.Name
						} else {
							rt.field = hvars[exprString(h.X)]
						}
					default:
						fail(s, "unrecognised handler expression")
					}
					if rt.field == "" {
						fail(s, "cannot tell which handler struct serves this route")
					}
					routes = append(routes, rt)
					return false
				}
				return true
			})
		}
	}
	return routes, perr
}

func exprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return exprString(x.X) + "." + x.Sel.Name
	case *ast.BasicLit:
		return x.Value
	}
	return ""
}

func isSelector(e ast.Expr, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == name
}

func stringLit(e ast.Expr) string {
	if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		s, _ := strconv.Unquote(lit.Value)
		return s
	}
	return ""
}

// docIndex holds doc comments: funcs by "Receiver.Method", types by "pkg.Type",
// fields by "pkg.Type.Field".
type docIndex struct{ funcs, types, fields map[string]string }

func parseDocs(dirs ...string) (*docIndex, error) {
	d := &docIndex{funcs: map[string]string{}, types: map[string]string{}, fields: map[string]string{}}
	fset := token.NewFileSet()
	for _, dir := range dirs {
		names, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
			if err != nil {
				return nil, err
			}
			pkg := f.Name.Name
			for _, decl := range f.Decls {
				switch x := decl.(type) {
				case *ast.FuncDecl:
					if x.Recv != nil && x.Doc != nil {
						recv := x.Recv.List[0].Type
						if se, ok := recv.(*ast.StarExpr); ok {
							recv = se.X
						}
						d.funcs[exprString(recv)+"."+x.Name.Name] = oneLine(x.Doc.Text())
					}
				case *ast.GenDecl:
					for _, s := range x.Specs {
						ts, ok := s.(*ast.TypeSpec)
						if !ok {
							continue
						}
						doc := ts.Doc
						if doc == nil && len(x.Specs) == 1 {
							doc = x.Doc
						}
						if doc != nil {
							d.types[pkg+"."+ts.Name.Name] = oneLine(doc.Text())
						}
						st, ok := ts.Type.(*ast.StructType)
						if !ok {
							continue
						}
						for _, fld := range st.Fields.List {
							c := fld.Doc
							if c == nil {
								c = fld.Comment
							}
							if c == nil {
								continue
							}
							for _, n := range fld.Names {
								d.fields[pkg+"."+ts.Name.Name+"."+n.Name] = oneLine(c.Text())
							}
						}
					}
				}
			}
		}
	}
	return d, nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// summarize turns "Place turns the bag into an order. More." into
// ("Turns the bag into an order", "More.").
func summarize(fn, doc string) (string, string) {
	if doc == "" {
		return splitCamel(fn), ""
	}
	doc = strings.TrimPrefix(doc, fn+" ")
	r := []rune(doc)
	r[0] = unicode.ToUpper(r[0])
	doc = string(r)
	first, rest, _ := strings.Cut(doc, ". ")
	return strings.TrimSuffix(first, "."), rest
}

func splitCamel(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteByte(' ')
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

var (
	timeType = reflect.TypeOf(time.Time{})
	uuidType = reflect.TypeOf(uuid.UUID{})
	rawType  = reflect.TypeOf(json.RawMessage{})
)

type schemaGen struct {
	docs  *docIndex
	comps map[string]any
	names map[reflect.Type]string
	used  map[string]reflect.Type
	errs  []string
}

func docKey(t reflect.Type) string {
	name, _, _ := strings.Cut(t.Name(), "[")
	return filepath.Base(t.PkgPath()) + "." + name
}

// of returns the schema for t, putting named structs in components.
func (g *schemaGen) of(t reflect.Type) map[string]any {
	switch t {
	case timeType:
		return map[string]any{"type": "string", "format": "date-time"}
	case uuidType:
		return map[string]any{"type": "string", "format": "uuid"}
	case rawType:
		return map[string]any{}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return g.of(t.Elem())
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int64, reflect.Uint64:
		return map[string]any{"type": "integer", "format": "int64"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "format": "byte"}
		}
		return map[string]any{"type": "array", "items": g.of(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": g.of(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		return map[string]any{"$ref": "#/components/schemas/" + g.component(t)}
	}
	g.errs = append(g.errs, "no schema for "+t.String())
	return map[string]any{}
}

func (g *schemaGen) component(t reflect.Type) string {
	if n, ok := g.names[t]; ok {
		return n
	}
	name := t.Name()
	if i := strings.IndexByte(name, '['); i >= 0 { // PaginatedResponse[pkg/path.OrderSummary]
		arg := name[i+1 : len(name)-1]
		name = name[:i] + "Of" + arg[strings.LastIndexByte(arg, '.')+1:]
	}
	// List[*X] and List[X] encode the same JSON, so they share one component.
	if other, ok := g.used[name]; ok && other != t && strings.ReplaceAll(other.Name(), "*", "") != strings.ReplaceAll(t.Name(), "*", "") {
		name = filepath.Base(t.PkgPath()) + name
	}
	g.names[t], g.used[name] = name, t

	props := map[string]any{}
	var required []string
	g.fields(t, props, &required)
	obj := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		obj["required"] = required
	}
	if d := g.docs.types[docKey(t)]; d != "" {
		obj["description"] = d
	}
	g.comps[name] = obj
	return name
}

// fields adds t's JSON fields (embedded structs flattened) to props. Fields bound only from the
// path or query string are left out.
func (g *schemaGen) fields(t reflect.Type, props map[string]any, required *[]string) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if f.Anonymous && name == "" && ft.Kind() == reflect.Struct {
			g.fields(ft, props, required)
			continue
		}
		if !f.IsExported() || (tag == "" && (f.Tag.Get("param") != "" || f.Tag.Get("query") != "")) {
			continue
		}
		if name == "" {
			name = f.Name
		}
		s, req := g.validated(g.of(f.Type), f.Tag.Get("validate"))
		g.describe(s, t, f)
		props[name] = s
		if req {
			*required = append(*required, name)
		}
	}
}

func (g *schemaGen) describe(s map[string]any, t reflect.Type, f reflect.StructField) {
	d := g.docs.fields[docKey(t)+"."+f.Name]
	if d == "" {
		return
	}
	if ref, ok := s["$ref"]; ok { // siblings of $ref are ignored in OpenAPI 3.0
		delete(s, "$ref")
		s["allOf"] = []any{map[string]any{"$ref": ref}}
	}
	s["description"] = d
}

// params lists t's path, query or header fields as OpenAPI parameters.
func (g *schemaGen) params(t reflect.Type, in, tagName string) []map[string]any {
	var out []map[string]any
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct {
			out = append(out, g.params(f.Type, in, tagName)...)
			continue
		}
		name := f.Tag.Get(tagName)
		if name == "" {
			continue
		}
		s, req := g.validated(g.of(f.Type), f.Tag.Get("validate"))
		p := map[string]any{"name": name, "in": in, "schema": s}
		if req || in == "path" {
			p["required"] = true
		}
		if d := g.docs.fields[docKey(t)+"."+f.Name]; d != "" {
			p["description"] = d
		}
		out = append(out, p)
	}
	return out
}

// validated applies go-playground validate rules to a schema and reports `required`.
func (g *schemaGen) validated(s map[string]any, tag string) (map[string]any, bool) {
	required := false
	target := s
	for _, rule := range strings.Split(tag, ",") {
		key, val, _ := strings.Cut(rule, "=")
		switch key {
		case "", "omitempty":
		case "required":
			required = required || isSame(target, s)
		case "dive":
			items, ok := target["items"].(map[string]any)
			if !ok {
				items, ok = target["additionalProperties"].(map[string]any)
			}
			if !ok {
				items = map[string]any{}
			}
			target = items
		case "min", "max", "len", "gt", "gte", "lt", "lte":
			n, err := strconv.ParseFloat(val, 64)
			if err != nil {
				g.errs = append(g.errs, "bad number in validate rule "+rule)
				continue
			}
			bound(target, key, n)
		case "oneof":
			var enum []any
			for _, v := range strings.Fields(val) {
				if target["type"] == "integer" {
					n, _ := strconv.Atoi(v)
					enum = append(enum, n)
				} else {
					enum = append(enum, v)
				}
			}
			target["enum"] = enum
		case "email":
			target["format"] = "email"
		case "url":
			target["format"] = "uri"
		case "uuid":
			target["format"] = "uuid"
		case "unique":
			target["uniqueItems"] = true
		case "numeric":
			target["pattern"] = `^[0-9]+$`
		case "alphanum":
			target["pattern"] = `^[A-Za-z0-9]+$`
		case "startswith":
			target["pattern"] = "^" + regexp.QuoteMeta(val)
		case "datetime":
			if val == "2006-01-02" {
				target["format"] = "date"
			} else {
				target["format"] = "date-time"
			}
		default:
			if re, ok := validation.Patterns[key]; ok {
				target["pattern"] = re.String()
				continue
			}
			g.errs = append(g.errs, "describe validate rule "+key+" in schemaGen.validated")
		}
	}
	return s, required
}

func isSame(a, b map[string]any) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

func bound(s map[string]any, key string, n float64) {
	var v any = n
	if n == float64(int64(n)) {
		v = int64(n)
	}
	names := map[string][2]string{
		"string": {"minLength", "maxLength"}, "array": {"minItems", "maxItems"},
		"object": {"minProperties", "maxProperties"}, "integer": {"minimum", "maximum"}, "number": {"minimum", "maximum"},
	}
	kw, ok := names[fmt.Sprint(s["type"])]
	if !ok {
		return
	}
	switch key {
	case "min", "gte":
		s[kw[0]] = v
	case "max", "lte":
		s[kw[1]] = v
	case "len":
		s[kw[0]], s[kw[1]] = v, v
	case "gt":
		s[kw[0]], s["exclusiveMinimum"] = v, true
	case "lt":
		s[kw[1]], s["exclusiveMaximum"] = v, true
	}
}

var errorResponses = map[string]string{
	"400": "Invalid input. `errors` lists the fields at fault.",
	"401": "Missing, expired or invalid access token.",
	"403": "Logged in, but this role (or a session without TOTP) may not do this.",
	"404": "Not found, or not yours.",
	"429": "Too many requests.",
}

func buildSpec() (map[string]any, error) {
	routes, err := parseRoutes()
	if err != nil {
		return nil, err
	}
	docs, err := parseDocs("../handler", "../model", "../service", "../errs", "../lib/storage")
	if err != nil {
		return nil, err
	}
	g := &schemaGen{docs: docs, comps: map[string]any{}, names: map[reflect.Type]string{}, used: map[string]reflect.Type{}}
	errRef := map[string]any{"$ref": "#/components/schemas/" + g.component(reflect.TypeOf(errs.HTTPError{}))}

	handlersType := reflect.TypeOf(handler.Handlers{})
	pathParam := regexp.MustCompile(`:(\w+)`)
	paths := map[string]map[string]any{}
	usedTags := map[string]bool{}
	var problems []string

	for _, rt := range routes {
		raw, isRaw := rawHandlers[rt.fn]
		if rt.kind == "raw" && !isRaw {
			problems = append(problems, fmt.Sprintf("%s %s: add %s to rawHandlers", rt.method, rt.path, rt.fn))
			continue
		}
		if raw.skip {
			continue
		}
		hf, ok := handlersType.FieldByName(rt.field)
		if !ok {
			problems = append(problems, "no handler.Handlers field "+rt.field)
			continue
		}
		m, ok := hf.Type.MethodByName(rt.fn)
		if !ok {
			problems = append(problems, fmt.Sprintf("no method %s.%s", rt.field, rt.fn))
			continue
		}

		tags := fileTags[rt.file]
		tag := tags[0]
		if rt.admin {
			tag = tags[1]
		}
		usedTags[tag] = true
		summary, desc := summarize(rt.fn, docs.funcs[hf.Type.Elem().Name()+"."+rt.fn])
		var notes []string
		if rt.admin {
			notes = append(notes, "Staff only, after TOTP.")
		}
		if len(rt.roles) > 0 {
			notes = append(notes, "Roles: "+strings.Join(rt.roles, ", ")+".")
		}
		if rt.rateLimit != "" {
			notes = append(notes, "Rate limit: "+rt.rateLimit+".")
		}
		if len(notes) > 0 {
			desc = strings.TrimSpace(desc + "\n\n" + strings.Join(notes, " "))
		}

		op := map[string]any{"tags": []string{tag}, "summary": summary}
		if desc != "" {
			op["description"] = desc
		}
		var params []map[string]any
		responses := map[string]any{}
		var reqT reflect.Type
		if rt.kind != "raw" {
			reqT = m.Type.In(2).Elem() // (receiver, echo.Context, *Req)
		}

		openPath := pathParam.ReplaceAllString(rt.path, "{$1}")
		if reqT != nil { // structs shared by POST /x and PUT /x/:id: keep params this path has
			for _, p := range g.params(reqT, "path", "param") {
				if strings.Contains(rt.path+"/", ":"+p["name"].(string)+"/") {
					params = append(params, p)
				}
			}
		}
		for _, pm := range pathParam.FindAllStringSubmatch(rt.path, -1) {
			if !slices.ContainsFunc(params, func(p map[string]any) bool { return p["name"] == pm[1] }) {
				params = append(params, map[string]any{"name": pm[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		if reqT != nil && (rt.method == "GET" || rt.method == "DELETE") {
			params = append(params, g.params(reqT, "query", "query")...)
		}
		if reqT != nil {
			params = append(params, g.params(reqT, "header", "header")...)
		}
		if len(params) > 0 {
			op["parameters"] = params
		}

		hasBody := false
		if reqT != nil && slices.Contains([]string{"POST", "PUT", "PATCH"}, rt.method) {
			props, required := map[string]any{}, []string{}
			g.fields(reqT, props, &required)
			if len(props) > 0 {
				hasBody = true
				op["requestBody"] = map[string]any{
					"required": len(required) > 0,
					"content":  map[string]any{"application/json": map[string]any{"schema": g.of(reqT)}},
				}
			}
		}
		if raw.multipart {
			hasBody = true
			op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"multipart/form-data": map[string]any{
				"schema": map[string]any{"type": "object", "required": []string{"file"},
					"properties": map[string]any{"file": map[string]any{"type": "string", "format": "binary", "description": "CSV file"}}},
			}}}
		}

		code := strconv.Itoa(rt.status)
		switch rt.kind {
		case "json":
			responses[code] = jsonResponse(http.StatusText(rt.status), g.of(m.Type.Out(0)))
		case "nocontent":
			responses[code] = map[string]any{"description": http.StatusText(rt.status)}
		case "file":
			ct, _, _ := strings.Cut(rt.contentType, ";")
			responses[code] = map[string]any{"description": http.StatusText(rt.status),
				"content": map[string]any{ct: map[string]any{"schema": map[string]any{"type": "string"}}}}
		case "raw":
			responses["200"] = jsonResponse("OK", g.of(reflect.TypeOf(raw.response)))
		}
		addErr := func(c string, when bool) {
			if when {
				responses[c] = map[string]any{"$ref": "#/components/responses/" + c}
			}
		}
		addErr("400", len(params) > 0 || hasBody)
		addErr("401", rt.auth)
		addErr("403", rt.admin || len(rt.roles) > 0)
		addErr("404", strings.Contains(rt.path, ":"))
		addErr("429", rt.rateLimit != "")
		responses["default"] = map[string]any{"$ref": "#/components/responses/default"}
		op["responses"] = responses
		if rt.auth {
			op["security"] = []any{map[string]any{"bearerAuth": []any{}}}
		}

		if paths[openPath] == nil {
			paths[openPath] = map[string]any{}
		}
		verb := strings.ToLower(rt.method)
		if _, dup := paths[openPath][verb]; dup {
			problems = append(problems, "duplicate route "+rt.method+" "+rt.path)
		}
		paths[openPath][verb] = op
	}
	problems = append(problems, g.errs...)
	if len(problems) > 0 {
		return nil, fmt.Errorf("openapi: %s", strings.Join(problems, "; "))
	}

	respComps := map[string]any{"default": jsonResponse("Any other error, such as the 409 conflicts listed on an endpoint.", errRef)}
	for c, d := range errorResponses {
		respComps[c] = jsonResponse(d, errRef)
	}
	var tagList []any
	for _, t := range tagOrder {
		if usedTags[t] {
			tagList = append(tagList, map[string]any{"name": t})
		}
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "Reet API", "version": "1.0.0", "description": apiIntro},
		"servers": []any{map[string]any{"url": "/"}},
		"tags":    tagList,
		"paths":   paths,
		"components": map[string]any{
			"schemas":   g.comps,
			"responses": respComps,
			"securitySchemes": map[string]any{"bearerAuth": map[string]any{
				"type": "http", "scheme": "bearer", "bearerFormat": "JWT",
				"description": "Access token from /api/v1/auth/otp/verify, /auth/totp/verify or /auth/refresh. Lasts 15 minutes.",
			}},
		},
	}, nil
}

func jsonResponse(desc string, schema map[string]any) map[string]any {
	return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
}

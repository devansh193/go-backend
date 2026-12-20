package e2e_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"reet/backend/internal/service"
)

func (a *app) sentKinds(kind string) []service.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []service.Message
	for _, m := range a.sent {
		if m.Kind == kind {
			out = append(out, m)
		}
	}
	return out
}

func (a *app) strOf(sql string, args ...any) string {
	a.t.Helper()
	var s string
	require.NoError(a.t, a.srv.DB.Pool.QueryRow(context.Background(), sql, args...).Scan(&s))
	return s
}

type reviewPage struct {
	Total int `json:"total"`
	Data  []struct {
		Rating     int     `json:"rating"`
		AuthorName string  `json:"authorName"`
		SizeBought *string `json:"sizeBought"`
		Reply      *string `json:"reply"`
	} `json:"data"`
	Summary struct {
		RatingAvg   float64        `json:"ratingAvg"`
		RatingCount int            `json:"ratingCount"`
		Stars       map[string]int `json:"stars"`
		Fit         map[string]int `json:"fit"`
	} `json:"summary"`
}

func TestReviews(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	ops := a.staffToken("order_ops")
	cat := a.staffToken("catalog_manager")
	login, _ := a.login(randomPhone())
	tok := login.AccessToken
	rec := a.do(call{method: http.MethodPatch, path: "/api/v1/me", token: tok, body: map[string]any{"name": "Asha Verma"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	a.fillCart(t, tok, f.kurtaVar, 1)
	rec = a.placeOrder(tok, a.address(t, tok, "110001"), "", "review-order-1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	orderID := decode[orderBody](t, rec).ID

	path := "/api/v1/products/cotton-kurta/reviews"
	review := map[string]any{"rating": 4, "title": " Lovely print ", "body": "Soft cotton, colour as shown.", "fit": "true_to_size"}
	rec = a.post(path, tok, review)
	assert.Equal(t, http.StatusForbidden, rec.Code, "not delivered yet")
	a.deliver(t, ops, orderID)
	rec = a.post(path, tok, map[string]any{"rating": 4, "photos": []string{"https://evil.example.com/x.jpg"}})
	assert.Equal(t, "PHOTO_URL", decode[errBody](t, rec).Code)
	rec = a.post("/api/v1/products/no-such-thing/reviews", tok, review)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	rec = a.post(path, tok, review)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	r := decode[map[string]any](t, rec)
	assert.Equal(t, "pending", r["status"])
	assert.Equal(t, "Lovely print", r["title"])
	assert.Equal(t, "M", r["sizeBought"])
	assert.Equal(t, "Asha", r["authorName"])
	assert.NotContains(t, r, "customerPhone")
	rec = a.post(path, tok, review)
	assert.Equal(t, "REVIEW_EXISTS", decode[errBody](t, rec).Code)

	list := func() reviewPage {
		rec := a.do(call{method: http.MethodGet, path: path})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return decode[reviewPage](t, rec)
	}
	assert.Zero(t, list().Total, "pending reviews stay hidden")

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/admin/reviews?status=pending", token: cat})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, decode[orderPage](t, rec).Total)
	id := r["id"].(string)
	moderate := "/api/v1/admin/reviews/" + id
	rec = a.do(call{method: http.MethodPatch, path: moderate, token: ops, body: map[string]any{"status": "approved"}})
	assert.Equal(t, http.StatusForbidden, rec.Code, "moderation is for catalog staff")
	rec = a.do(call{method: http.MethodPatch, path: moderate, token: cat, body: map[string]any{}})
	assert.Equal(t, "NOTHING_TO_CHANGE", decode[errBody](t, rec).Code)
	rec = a.do(call{method: http.MethodPatch, path: moderate, token: cat, body: map[string]any{"status": "approved", "reply": "Thank you, Asha!"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	page := list()
	require.Equal(t, 1, page.Total)
	assert.Equal(t, "Asha", page.Data[0].AuthorName)
	assert.Equal(t, "Thank you, Asha!", *page.Data[0].Reply)
	assert.InDelta(t, 4.0, page.Summary.RatingAvg, 0.001)
	assert.Equal(t, 1, page.Summary.Stars["4"])
	assert.Equal(t, 1, page.Summary.Fit["true_to_size"])
	product := func() map[string]any {
		rec := a.do(call{method: http.MethodGet, path: "/api/v1/products/cotton-kurta"})
		return decode[map[string]any](t, rec)
	}
	assert.InDelta(t, 4.0, product()["ratingAvg"], 0.001)
	assert.InDelta(t, 1.0, product()["ratingCount"], 0)
	rec = a.do(call{method: http.MethodGet, path: path + "?rating=5"})
	assert.Zero(t, decode[reviewPage](t, rec).Total)

	rec = a.do(call{method: http.MethodPatch, path: moderate, token: cat, body: map[string]any{"status": "rejected"}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Zero(t, list().Total)
	assert.InDelta(t, 0.0, product()["ratingCount"], 0, "rejected reviews leave the rating")
}

func TestStockAlertsAndBagReminders(t *testing.T) {
	a := newApp(t)
	f := newShop(t, a)
	cat := a.staffToken("catalog_manager")
	ctx := context.Background()
	login, _ := a.login(randomPhone())
	tok := login.AccessToken
	notify := "/api/v1/variants/" + f.kurtaVar + "/notify-me"

	rec := a.post(notify, tok, nil)
	assert.Equal(t, "IN_STOCK", decode[errBody](t, rec).Code)
	setStock := func(n int) {
		rec := a.do(call{method: http.MethodPatch, path: "/api/v1/admin/variants/" + f.kurtaVar + "/stock", token: cat, body: map[string]any{"stock": n}})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
	setStock(0)
	for range 2 {
		rec = a.post(notify, tok, nil)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	}
	n, err := a.services.Notices.SendStockAlerts(ctx)
	require.NoError(t, err)
	assert.Zero(t, n, "still sold out")
	setStock(3)
	n, err = a.services.Notices.SendStockAlerts(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, _ = a.services.Notices.SendStockAlerts(ctx)
	assert.Zero(t, n, "each alert goes out once")
	sent := a.sentKinds("back_in_stock")
	require.Len(t, sent, 1)
	assert.Equal(t, login.User.ID, a.strOf(`SELECT id::text FROM users WHERE phone = $1`, sent[0].Phone))
	assert.Equal(t, map[string]string{"product": "Cotton Kurta", "size": "M"}, sent[0].SMSVars)

	// Bag reminders: opted-in customers only, 2 to 24 hours after the bag last changed.
	optedIn, _ := a.login(randomPhone())
	quiet, _ := a.login(randomPhone())
	for _, l := range []loginBody{optedIn, quiet} {
		a.fillCart(t, l.AccessToken, f.sareeVar, 1)
	}
	a.exec(`UPDATE users SET marketing_consent = true WHERE id = $1`, optedIn.User.ID)
	noon := time.Date(2026, 12, 20, 12, 0, 0, 0, time.FixedZone("IST", 19800))
	n, _ = a.services.Notices.SendCartReminders(ctx, noon)
	assert.Zero(t, n, "bag changed just now")
	// The updated_at trigger would overwrite the backdated time.
	a.exec(`ALTER TABLE cart_items DISABLE TRIGGER cart_items_set_updated_at`)
	a.exec(`UPDATE cart_items SET updated_at = now() - interval '3 hours'`)
	a.exec(`ALTER TABLE cart_items ENABLE TRIGGER cart_items_set_updated_at`)
	n, _ = a.services.Notices.SendCartReminders(ctx, noon.Add(11*time.Hour))
	assert.Zero(t, n, "no promotional SMS at 11pm")
	n, err = a.services.Notices.SendCartReminders(ctx, noon)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	n, _ = a.services.Notices.SendCartReminders(ctx, noon)
	assert.Zero(t, n, "one reminder every few days")
	sent = a.sentKinds("cart_reminder")
	require.Len(t, sent, 1)
	assert.Equal(t, optedIn.User.ID, a.strOf(`SELECT id::text FROM users WHERE phone = $1`, sent[0].Phone))
	assert.Contains(t, sent[0].Body, "1 item in your Reet bag")
}

func TestContent(t *testing.T) {
	a := newApp(t)
	newShop(t, a)
	cms := a.staffToken("catalog_manager")
	ops := a.staffToken("order_ops")

	rec := a.post("/api/v1/admin/pages", ops, map[string]any{"slug": "returns", "title": "Returns"})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	rec = a.post("/api/v1/admin/pages", cms, map[string]any{"slug": "returns", "title": "Returns policy", "body": "# Returns\n\n7 days."})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	pageID := decode[map[string]any](t, rec)["id"].(string)
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/pages/returns"})
	assert.Equal(t, http.StatusNotFound, rec.Code, "drafts are hidden")
	rec = a.do(call{method: http.MethodPut, path: "/api/v1/admin/pages/" + pageID, token: cms,
		body: map[string]any{"slug": "returns", "title": "Returns policy", "body": "# Returns\n\n7 days.", "isPublished": true}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/pages/returns"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "# Returns\n\n7 days.", decode[map[string]any](t, rec)["body"])

	now := time.Now()
	banner := func(title string, active bool, starts, ends *time.Time) *http.Response {
		rec := a.post("/api/v1/admin/banners", cms, map[string]any{"title": title, "imageUrl": "https://cdn.example.com/" + title + ".jpg",
			"linkUrl": "/collections/wedding-edit", "isActive": active, "startsAt": starts, "endsAt": ends})
		return rec.Result()
	}
	later, past := now.Add(48*time.Hour), now.Add(-time.Hour)
	assert.Equal(t, http.StatusCreated, banner("live", true, &past, &later).StatusCode)
	assert.Equal(t, http.StatusCreated, banner("next-week", true, &later, nil).StatusCode)
	assert.Equal(t, http.StatusCreated, banner("off", false, nil, nil).StatusCode)
	assert.Equal(t, http.StatusBadRequest, banner("backwards", true, &later, &past).StatusCode)

	saree := a.strOf(`SELECT id::text FROM products WHERE slug = 'silk-saree'`)
	kurta := a.strOf(`SELECT id::text FROM products WHERE slug = 'cotton-kurta'`)
	rec = a.post("/api/v1/admin/collections", cms, map[string]any{"slug": "wedding-edit", "name": "Wedding edit",
		"isActive": true, "showOnHome": true, "productIds": []string{saree, kurta, saree}})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "a product once")
	rec = a.post("/api/v1/admin/collections", cms, map[string]any{"slug": "wedding-edit", "name": "Wedding edit",
		"isActive": true, "showOnHome": true, "productIds": []string{saree, kurta}})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	col := decode[map[string]any](t, rec)
	assert.Equal(t, []any{saree, kurta}, col["productIds"])

	rec = a.do(call{method: http.MethodGet, path: "/api/v1/home"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	home := decode[struct {
		Banners []struct {
			Title string `json:"title"`
		} `json:"banners"`
		Collections []struct {
			Slug     string `json:"slug"`
			Products []struct {
				Slug string `json:"slug"`
			} `json:"products"`
		} `json:"collections"`
	}](t, rec)
	require.Len(t, home.Banners, 1)
	assert.Equal(t, "live", home.Banners[0].Title)
	require.Len(t, home.Collections, 1)
	require.Len(t, home.Collections[0].Products, 2)
	assert.Equal(t, "silk-saree", home.Collections[0].Products[0].Slug, "in the order staff set")

	assert.Equal(t, []string{"Silk Saree", "Cotton Kurta"}, names(a.cards(t, "collection=wedding-edit")))
	assert.Equal(t, []string{"Cotton Kurta", "Silk Saree"}, names(a.cards(t, "collection=wedding-edit&sort=price_asc")))
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/collections/wedding-edit"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, decode[map[string]any](t, rec), "productIds")

	rec = a.do(call{method: http.MethodPut, path: "/api/v1/admin/collections/" + col["id"].(string), token: cms,
		body: map[string]any{"slug": "wedding-edit", "name": "Wedding edit", "isActive": false}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.InDelta(t, 2.0, decode[map[string]any](t, rec)["productCount"], 0, "omitting productIds keeps them")
	rec = a.do(call{method: http.MethodGet, path: "/api/v1/collections/wedding-edit"})
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Empty(t, names(a.cards(t, "collection=wedding-edit")))
}

func TestGrievances(t *testing.T) {
	a := newApp(t)
	newShop(t, a)
	ops := a.staffToken("order_ops")
	body := map[string]any{"name": "Meena Iyer", "phone": "98765 43210", "email": "meena@example.com",
		"orderNumber": "rt100001", "category": "delivery", "message": "My parcel shows delivered but I never got it."}

	rec := a.post("/api/v1/grievances", "", map[string]any{"name": "M", "phone": "12345", "category": "other", "message": "short"})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = a.post("/api/v1/grievances", "", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	g := decode[map[string]any](t, rec)
	number := g["number"].(string)
	assert.Regexp(t, `^GRV\d{6}$`, number)
	assert.Equal(t, "open", g["status"])
	ack := a.sentKinds("grievance")
	require.Len(t, ack, 1)
	assert.Equal(t, "+919876543210", ack[0].Phone)
	assert.Equal(t, map[string]string{"ticket": number, "status": "received"}, ack[0].SMSVars)

	track := "/api/v1/grievances/" + number + "?phone="
	rec = a.do(call{method: http.MethodGet, path: track + "%2B919999999999"})
	assert.Equal(t, http.StatusNotFound, rec.Code, "the number alone isn't enough")
	rec = a.do(call{method: http.MethodGet, path: track + "9876543210"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	list := func(q string) []map[string]any {
		rec := a.do(call{method: http.MethodGet, path: "/api/v1/admin/grievances" + q, token: ops})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return decode[struct {
			Data []map[string]any `json:"data"`
		}](t, rec).Data
	}
	require.Len(t, list("?q="+number), 1)
	assert.Equal(t, "RT100001", list("?q=" + number)[0]["orderNumber"])
	assert.Empty(t, list("?overdue=true"))
	a.exec(`UPDATE grievances SET created_at = now() - interval '26 days' WHERE number = $1`, number)
	overdue := list("?overdue=true")
	require.Len(t, overdue, 1)
	assert.Equal(t, true, overdue[0]["overdue"])

	id := overdue[0]["id"].(string)
	update := func(b map[string]any) *http.Response {
		return a.do(call{method: http.MethodPatch, path: "/api/v1/admin/grievances/" + id, token: ops, body: b}).Result()
	}
	assert.Equal(t, http.StatusOK, update(map[string]any{"status": "in_progress", "staffNotes": "Courier asked for POD"}).StatusCode)
	rec = a.do(call{method: http.MethodPatch, path: "/api/v1/admin/grievances/" + id, token: ops, body: map[string]any{"status": "resolved"}})
	assert.Equal(t, "RESOLUTION_REQUIRED", decode[errBody](t, rec).Code)
	assert.Equal(t, http.StatusOK, update(map[string]any{"status": "resolved",
		"resolution": "The courier confirmed a wrong delivery. We've shipped a replacement, RT100002."}).StatusCode)
	resolved := a.sentKinds("grievance")
	require.Len(t, resolved, 2)
	assert.Equal(t, "resolved", resolved[1].SMSVars["status"])
	assert.Contains(t, resolved[1].Body, "shipped a replacement")

	rec = a.do(call{method: http.MethodGet, path: track + "9876543210"})
	st := decode[map[string]any](t, rec)
	assert.Equal(t, "resolved", st["status"])
	assert.NotNil(t, st["resolvedAt"])
	assert.NotContains(t, st, "staffNotes")
	assert.Empty(t, list("?overdue=true"), "resolved ones are not overdue")
}

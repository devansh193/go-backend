package repository

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"reet/backend/internal/model"
)

type GrievanceRepository struct{ db DBTX }

const grievanceSelect = `SELECT id, number, name, phone, email, order_number, category, message, status, resolution,
	staff_notes, resolved_at, created_at, updated_at, count(*) OVER () AS total FROM grievances`

func (r *GrievanceRepository) Insert(ctx context.Context, g *model.Grievance) (*model.Grievance, error) {
	return getOne[model.Grievance](ctx, r.db, `
		WITH g AS (
			INSERT INTO grievances (number, name, phone, email, order_number, category, message)
			VALUES ('GRV' || nextval('grievance_number_seq'), $1, $2, $3, $4, $5, $6) RETURNING *
		) `+strings.Replace(grievanceSelect, "FROM grievances", "FROM g", 1),
		g.Name, g.Phone, g.Email, g.OrderNumber, g.Category, g.Message)
}

func (r *GrievanceRepository) Get(ctx context.Context, id uuid.UUID) (*model.Grievance, error) {
	return getOne[model.Grievance](ctx, r.db, grievanceSelect+` WHERE id = $1`, id)
}

func (r *GrievanceRepository) ByNumber(ctx context.Context, number, phone string) (*model.Grievance, error) {
	return getOne[model.Grievance](ctx, r.db, grievanceSelect+` WHERE number = $1 AND phone = $2`, number, phone)
}

type GrievanceFilter struct {
	Status      string
	OverdueDays int // > 0: only unresolved ones older than this many days
	Q           string
	Limit       int
	Offset      int
}

// List runs oldest first, so the ones closest to the deadline come first.
func (r *GrievanceRepository) List(ctx context.Context, f GrievanceFilter) ([]model.Grievance, error) {
	var a sqlArgs
	w := []string{"true"}
	if f.Status != "" {
		w = append(w, "status = "+a.add(f.Status))
	}
	if f.OverdueDays > 0 {
		w = append(w, "status <> 'resolved' AND created_at < now() - make_interval(days => "+a.add(f.OverdueDays)+")")
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		p := a.add(q)
		w = append(w, "(number = upper("+p+") OR order_number = upper("+p+") OR phone LIKE '%' || "+p+")")
	}
	return getAll[model.Grievance](ctx, r.db, grievanceSelect+` WHERE `+strings.Join(w, " AND ")+`
		ORDER BY created_at, id LIMIT `+a.add(f.Limit)+` OFFSET `+a.add(f.Offset), a...)
}

// Update sets the status, customer-facing resolution and staff notes (nil leaves each as it is).
func (r *GrievanceRepository) Update(ctx context.Context, id uuid.UUID, status, resolution, notes *string) (*model.Grievance, error) {
	return getOne[model.Grievance](ctx, r.db, `
		WITH g AS (
			UPDATE grievances SET status = COALESCE($2, status), resolution = COALESCE($3, resolution),
				staff_notes = COALESCE($4, staff_notes),
				resolved_at = CASE WHEN COALESCE($2, status) = 'resolved' THEN COALESCE(resolved_at, now()) END
			WHERE id = $1 RETURNING *
		) `+strings.Replace(grievanceSelect, "FROM grievances", "FROM g", 1), id, status, resolution, notes)
}

package repository

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"reet/backend/internal/model"
)

const addressCols = `id, created_at, updated_at, user_id, name, phone, line1, line2, landmark,
	pincode, city, state, type, is_default`

type AddressRepository struct{ db DBTX }

func (r *AddressRepository) WithTx(tx pgx.Tx) *AddressRepository { return &AddressRepository{db: tx} }

func (r *AddressRepository) List(ctx context.Context, userID uuid.UUID) ([]model.Address, error) {
	return getAll[model.Address](ctx, r.db, `SELECT `+addressCols+` FROM addresses
		WHERE user_id = $1 ORDER BY is_default DESC, created_at DESC`, userID)
}

func (r *AddressRepository) Get(ctx context.Context, userID, id uuid.UUID) (*model.Address, error) {
	return getOne[model.Address](ctx, r.db, `SELECT `+addressCols+` FROM addresses
		WHERE id = $1 AND user_id = $2`, id, userID)
}

func (r *AddressRepository) Count(ctx context.Context, userID uuid.UUID) (int, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT count(*) FROM addresses WHERE user_id = $1`, userID).Scan(&n)
	return n, err
}

func (r *AddressRepository) ClearDefault(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE addresses SET is_default = false WHERE user_id = $1 AND is_default`, userID)
	return err
}

func (r *AddressRepository) Create(ctx context.Context, a *model.Address) (*model.Address, error) {
	return getOne[model.Address](ctx, r.db, `
		INSERT INTO addresses (user_id, name, phone, line1, line2, landmark, pincode, city, state, type, is_default)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+addressCols,
		a.UserID, a.Name, a.Phone, a.Line1, a.Line2, a.Landmark, a.Pincode, a.City, a.State, a.Type, a.IsDefault)
}

func (r *AddressRepository) Update(ctx context.Context, a *model.Address) (*model.Address, error) {
	return getOne[model.Address](ctx, r.db, `
		UPDATE addresses SET name = $3, phone = $4, line1 = $5, line2 = $6, landmark = $7,
			pincode = $8, city = $9, state = $10, type = $11, is_default = $12
		WHERE id = $1 AND user_id = $2
		RETURNING `+addressCols,
		a.ID, a.UserID, a.Name, a.Phone, a.Line1, a.Line2, a.Landmark, a.Pincode, a.City, a.State, a.Type, a.IsDefault)
}

func (r *AddressRepository) Delete(ctx context.Context, userID, id uuid.UUID) (bool, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM addresses WHERE id = $1 AND user_id = $2`, id, userID)
	return tag.RowsAffected() == 1, err
}

type PincodeRepository struct{ db DBTX }

func (r *PincodeRepository) WithTx(tx pgx.Tx) *PincodeRepository { return &PincodeRepository{db: tx} }

func (r *PincodeRepository) Get(ctx context.Context, pincode string) (*model.Pincode, error) {
	return getOne[model.Pincode](ctx, r.db, `SELECT pincode, district, state, gst_state_code, serviceable, cod_allowed
		FROM pincodes WHERE pincode = $1`, pincode)
}

// Upsert inserts or refreshes pincode master data without touching the serviceable/cod flags.
func (r *PincodeRepository) Upsert(ctx context.Context, pins, districts, states, codes []string) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		INSERT INTO pincodes (pincode, district, state, gst_state_code)
		SELECT * FROM unnest($1::text[], $2::text[], $3::text[], $4::text[])
		ON CONFLICT (pincode) DO UPDATE
			SET district = EXCLUDED.district, state = EXCLUDED.state, gst_state_code = EXCLUDED.gst_state_code`,
		pins, districts, states, codes)
	return tag.RowsAffected(), err
}

// SetFlags updates serviceable/cod_allowed for known pincodes and returns how many matched.
func (r *PincodeRepository) SetFlags(ctx context.Context, pins []string, serviceable, cod []bool) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE pincodes p SET serviceable = v.s, cod_allowed = v.c
		FROM unnest($1::text[], $2::bool[], $3::bool[]) AS v(pin, s, c)
		WHERE p.pincode = v.pin`, pins, serviceable, cod)
	return tag.RowsAffected(), err
}

type AuditRepository struct{ db DBTX }

func (r *AuditRepository) Insert(
	ctx context.Context, actorID *uuid.UUID, method, route, path string, status int, body []byte, ip string,
) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, method, route, path, status, body, ip)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, actorID, method, route, path, status, body, ip)
	return err
}

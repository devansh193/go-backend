package service

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"

	"reet/backend/internal/errs"
	"reet/backend/internal/model"
	"reet/backend/internal/repository"
)

type PincodeService struct {
	pincodes *repository.PincodeRepository
}

func NewPincodeService(repos *repository.Repositories) *PincodeService {
	return &PincodeService{pincodes: repos.Pincodes}
}

func (s *PincodeService) Get(ctx context.Context, pin string) (*model.Pincode, error) {
	p, err := s.pincodes.Get(ctx, pin)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.NewNotFoundError("We don't recognise this pincode", true, nil)
	}
	return p, err
}

type FlagImportResult struct {
	Rows    int      `json:"rows"`
	Updated int64    `json:"updated"`
	Errors  []string `json:"errors"`
}

// ImportFlags reads a CSV with header pincode,serviceable,cod_allowed (true/false, yes/no, 1/0)
// and updates known pincodes. Unknown pincodes are counted as not updated.
func (s *PincodeService) ImportFlags(ctx context.Context, r io.Reader) (*FlagImportResult, error) {
	rows, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, errs.BadRequest("CSV_INVALID", "Could not read CSV: "+err.Error())
	}
	if len(rows) < 2 {
		return nil, errs.BadRequest("CSV_EMPTY", "CSV needs a header and at least one row")
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	for _, need := range []string{"pincode", "serviceable", "cod_allowed"} {
		if _, ok := col[need]; !ok {
			return nil, errs.BadRequest("CSV_HEADER", "CSV header must include pincode, serviceable, cod_allowed")
		}
	}

	res := &FlagImportResult{Rows: len(rows) - 1, Errors: []string{}}
	var pins []string
	var svc, cod []bool
	for i, row := range rows[1:] {
		line := i + 2
		pin := strings.TrimSpace(cell(row, col["pincode"]))
		sv, ok1 := parseBool(cell(row, col["serviceable"]))
		cd, ok2 := parseBool(cell(row, col["cod_allowed"]))
		if len(pin) != 6 || !ok1 || !ok2 {
			res.Errors = append(res.Errors, fmt.Sprintf("line %d: invalid row", line))
			continue
		}
		pins, svc, cod = append(pins, pin), append(svc, sv), append(cod, cd)
	}
	if len(pins) > 0 {
		res.Updated, err = s.pincodes.SetFlags(ctx, pins, svc, cod)
		if err != nil {
			return nil, err
		}
	}
	return res, nil
}

func cell(row []string, i int) string {
	if i < len(row) {
		return row[i]
	}
	return ""
}

func parseBool(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "y", "1":
		return true, true
	case "false", "no", "n", "0":
		return false, true
	}
	return false, false
}

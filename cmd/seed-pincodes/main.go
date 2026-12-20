// Command seed-pincodes loads the India Post "All India Pincode Directory" CSV
// (data.gov.in) into the pincodes table. Re-running it refreshes district/state
// and keeps the serviceable / cod_allowed flags set by ops.
//
//	go run ./cmd/seed-pincodes path/to/pincodes.csv
package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"strings"

	"github.com/rs/zerolog"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"reet/backend/internal/config"
	"reet/backend/internal/database"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// GST state codes keyed by the upper-case state name used in the India Post file.
var gstStateCodes = map[string]string{
	"JAMMU AND KASHMIR": "01", "HIMACHAL PRADESH": "02", "PUNJAB": "03", "CHANDIGARH": "04",
	"UTTARAKHAND": "05", "HARYANA": "06", "DELHI": "07", "RAJASTHAN": "08", "UTTAR PRADESH": "09",
	"BIHAR": "10", "SIKKIM": "11", "ARUNACHAL PRADESH": "12", "NAGALAND": "13", "MANIPUR": "14",
	"MIZORAM": "15", "TRIPURA": "16", "MEGHALAYA": "17", "ASSAM": "18", "WEST BENGAL": "19",
	"JHARKHAND": "20", "ODISHA": "21", "CHHATTISGARH": "22", "MADHYA PRADESH": "23", "GUJARAT": "24",
	"DADRA AND NAGAR HAVELI AND DAMAN AND DIU": "26", "MAHARASHTRA": "27", "KARNATAKA": "29", "GOA": "30",
	"LAKSHADWEEP": "31", "KERALA": "32", "TAMIL NADU": "33", "PUDUCHERRY": "34",
	"ANDAMAN AND NICOBAR ISLANDS": "35", "TELANGANA": "36", "ANDHRA PRADESH": "37", "LADAKH": "38",
}

func normState(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "&", "AND")
	s = strings.TrimPrefix(s, "THE ")
	s = strings.Join(strings.Fields(s), " ")
	switch s {
	case "ORISSA":
		return "ODISHA"
	case "PONDICHERRY":
		return "PUDUCHERRY"
	case "DADRA AND NAGAR HAVELI", "DAMAN AND DIU":
		return "DADRA AND NAGAR HAVELI AND DAMAN AND DIU"
	}
	return s
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: seed-pincodes <pincodes.csv>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(path string) error {
	f, err := os.Open(path) //nolint:gosec // G304: the operator passes the CSV path
	if err != nil {
		return err
	}
	defer f.Close()

	rd := csv.NewReader(f)
	rd.FieldsPerRecord = -1
	rows, err := rd.ReadAll()
	if err != nil {
		return err
	}
	if len(rows) < 2 {
		return fmt.Errorf("csv has no data rows")
	}

	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	pinCol, okP := col["pincode"]
	distCol, okD := col["district"]
	if !okD {
		distCol, okD = col["districtname"]
	}
	stateCol, okS := col["statename"]
	if !okP || !okD || !okS {
		return fmt.Errorf("need columns pincode, district (or districtname), statename; got %v", rows[0])
	}

	title := cases.Title(language.English)
	seen := map[string]bool{}
	unknownStates := map[string]int{}
	var pins, districts, states, codes []string
	for _, r := range rows[1:] {
		if len(r) <= max(pinCol, distCol, stateCol) {
			continue
		}
		pin := strings.TrimSpace(r[pinCol])
		if len(pin) != 6 || seen[pin] {
			continue
		}
		st := normState(r[stateCol])
		code, ok := gstStateCodes[st]
		if !ok {
			unknownStates[st]++
			continue
		}
		seen[pin] = true
		pins = append(pins, pin)
		districts = append(districts, title.String(strings.ToLower(strings.TrimSpace(r[distCol]))))
		states = append(states, title.String(strings.ToLower(st)))
		codes = append(codes, code)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	log := zerolog.New(os.Stderr).With().Timestamp().Logger()
	ctx := context.Background()
	if err := database.Migrate(ctx, &log, cfg); err != nil {
		return err
	}
	db, err := database.New(cfg, &log, nil)
	if err != nil {
		return err
	}
	defer db.Close()

	repos := repository.NewRepositories(&server.Server{DB: db})
	n, err := repos.Pincodes.Upsert(ctx, pins, districts, states, codes)
	if err != nil {
		return err
	}
	fmt.Printf("upserted %d pincodes\n", n)
	for st, c := range unknownStates {
		fmt.Printf("skipped %d rows with unknown state %q\n", c, st)
	}
	return nil
}

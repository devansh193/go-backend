package validation

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/go-playground/validator/v10"
	"github.com/labstack/echo/v4"
	"reet/backend/internal/errs"
)

type Validatable interface {
	Validate() error
}

type CustomValidationError struct {
	Field   string
	Message string
}

type CustomValidationErrors []CustomValidationError

func (c CustomValidationErrors) Error() string {
	return "Validation failed"
}

func BindAndValidate(c echo.Context, payload Validatable) error {
	// Echo's Bind skips headers; BindHeaders fills only fields tagged header:"…".
	err := c.Bind(payload)
	if err == nil {
		err = (&echo.DefaultBinder{}).BindHeaders(c, payload)
	}
	if err != nil {
		message := "Invalid request body"
		var he *echo.HTTPError
		if errors.As(err, &he) {
			if m, ok := he.Message.(string); ok {
				message = m
			}
		}
		return errs.NewBadRequestError(message, false, nil, nil, nil)
	}

	if msg, fieldErrors := validateStruct(payload); fieldErrors != nil {
		return errs.NewBadRequestError(msg, true, nil, fieldErrors, nil)
	}

	return nil
}

func validateStruct(v Validatable) (string, []errs.FieldError) {
	if err := v.Validate(); err != nil {
		return extractValidationErrors(err)
	}
	return "", nil
}

func extractValidationErrors(err error) (string, []errs.FieldError) {
	var fieldErrors []errs.FieldError
	var validationErrors validator.ValidationErrors
	if !errors.As(err, &validationErrors) {
		var customValidationErrors CustomValidationErrors
		if !errors.As(err, &customValidationErrors) {
			return err.Error(), []errs.FieldError{{Field: "", Error: err.Error()}}
		}
		for _, err := range customValidationErrors {
			fieldErrors = append(fieldErrors, errs.FieldError{
				Field: err.Field,
				Error: err.Message,
			})
		}
	}

	for _, err := range validationErrors {
		field := err.Field()
		var msg string

		switch err.Tag() {
		case "required":
			msg = "is required"
		case "min":
			if err.Type().Kind() == reflect.String {
				msg = fmt.Sprintf("must be at least %s characters", err.Param())
			} else {
				msg = fmt.Sprintf("must be at least %s", err.Param())
			}
		case "max":
			if err.Type().Kind() == reflect.String {
				msg = fmt.Sprintf("must not exceed %s characters", err.Param())
			} else {
				msg = fmt.Sprintf("must not exceed %s", err.Param())
			}
		case "oneof":
			msg = fmt.Sprintf("must be one of: %s", err.Param())
		case "email":
			msg = "must be a valid email address"
		case "e164":
			msg = "must be a valid phone number with country code"
		case "in_phone":
			msg = "must be a valid Indian mobile number"
		case "pincode":
			msg = "must be a valid 6-digit pincode"
		case "slug":
			msg = "must be lower-case letters, digits and single hyphens"
		case "sku":
			msg = "must be 2-64 letters, digits, '.', '_' or '-'"
		case "uuid":
			msg = "must be a valid UUID"
		case "uuidList":
			msg = "must be a comma-separated list of valid UUIDs"
		case "dive":
			msg = "some items are invalid"
		default:
			if err.Param() != "" {
				msg = fmt.Sprintf("%s: %s:%s", field, err.Tag(), err.Param())
			} else {
				msg = fmt.Sprintf("%s: %s", field, err.Tag())
			}
		}

		fieldErrors = append(fieldErrors, errs.FieldError{
			Field: field,
			Error: msg,
		})
	}

	return "Validation failed", fieldErrors
}

var uuidRegex = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func IsValidUUID(uuid string) bool {
	return uuidRegex.MatchString(uuid)
}

var (
	indianPhoneRegex = regexp.MustCompile(`^\+91[6-9]\d{9}$`)
	pincodeRegex     = regexp.MustCompile(`^[1-9]\d{5}$`)
	slugRegex        = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	skuRegex         = regexp.MustCompile(`^[A-Za-z0-9._-]{2,64}$`)
	upiRegex         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,255}@[A-Za-z][A-Za-z0-9]{1,63}$`)
	nonSlugChars     = regexp.MustCompile(`[^a-z0-9]+`)
	validate         = newValidator()
)

// Patterns are the custom string validators by tag name. The OpenAPI spec test reuses them.
var Patterns = map[string]*regexp.Regexp{
	"in_phone": indianPhoneRegex,
	"pincode":  pincodeRegex,
	"slug":     slugRegex,
	"upi":      upiRegex,
	"sku":      skuRegex,
}

func newValidator() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	// Report json field names in errors instead of Go field names.
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		for _, tag := range []string{"json", "query", "param", "header"} {
			name := strings.SplitN(f.Tag.Get(tag), ",", 2)[0]
			if name != "" && name != "-" {
				return name
			}
		}
		return f.Name
	})
	for tag, re := range Patterns {
		_ = v.RegisterValidation(tag, func(fl validator.FieldLevel) bool {
			return re.MatchString(fl.Field().String())
		})
	}
	return v
}

// IsSlug reports whether s is a valid URL slug.
func IsSlug(s string) bool { return slugRegex.MatchString(s) }

// IsSKU reports whether s is a valid SKU.
func IsSKU(s string) bool { return skuRegex.MatchString(s) }

// Slugify turns "Indigo Block-Print Kurta (Set of 2)" into "indigo-block-print-kurta-set-of-2".
// Returns "" when nothing ASCII-alphanumeric is left (e.g. a Hindi-only name).
func Slugify(name string) string {
	s := strings.Trim(nonSlugChars.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 80 {
		s = strings.TrimRight(s[:80], "-")
	}
	return s
}

// Struct validates s with the shared validator (json names, in_phone, pincode tags).
func Struct(s any) error {
	return validate.Struct(s)
}

// NormalizePhone turns "98765 43210", "09876543210" or "919876543210" into "+919876543210".
// Anything else is returned trimmed so the in_phone tag rejects it.
func NormalizePhone(p string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, p)
	switch {
	case len(digits) == 10:
		return "+91" + digits
	case len(digits) == 11 && digits[0] == '0':
		return "+91" + digits[1:]
	case len(digits) == 12 && strings.HasPrefix(digits, "91"):
		return "+" + digits
	}
	return strings.TrimSpace(p)
}

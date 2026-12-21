package model

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

const (
	RoleCustomer       = "customer"
	RoleSuperAdmin     = "super_admin"
	RoleStoreManager   = "store_manager"
	RoleOrderOps       = "order_ops"
	RoleCatalogManager = "catalog_manager"
)

// StaffRoles is every role allowed into /admin.
var StaffRoles = []string{RoleSuperAdmin, RoleStoreManager, RoleOrderOps, RoleCatalogManager}

func IsStaff(role string) bool {
	return slices.Contains(StaffRoles, role)
}

type User struct {
	Base
	Phone            string     `json:"phone" db:"phone"`
	Name             *string    `json:"name" db:"name"`
	Email            *string    `json:"email" db:"email"`
	Role             string     `json:"role" db:"role"`
	IsBlocked        bool       `json:"isBlocked" db:"is_blocked"`
	RTOCount         int        `json:"-" db:"rto_count"`
	ConsentVersion   *string    `json:"consentVersion" db:"consent_version"`
	ConsentAt        *time.Time `json:"consentAt" db:"consent_at"`
	MarketingConsent bool       `json:"marketingConsent" db:"marketing_consent"`
	TOTPSecretEnc    []byte     `json:"-" db:"totp_secret_enc"`
	TOTPEnabled      bool       `json:"totpEnabled" db:"totp_enabled"`
	DeletedAt        *time.Time `json:"-" db:"deleted_at"`
}

type Session struct {
	ID        uuid.UUID  `db:"id"`
	UserID    uuid.UUID  `db:"user_id"`
	MFA       bool       `db:"mfa"`
	ExpiresAt time.Time  `db:"expires_at"`
	RevokedAt *time.Time `db:"revoked_at"`
}

type Address struct {
	Base
	UserID    uuid.UUID `json:"-" db:"user_id"`
	Name      string    `json:"name" db:"name"`
	Phone     string    `json:"phone" db:"phone"`
	Line1     string    `json:"line1" db:"line1"`
	Line2     *string   `json:"line2" db:"line2"`
	Landmark  *string   `json:"landmark" db:"landmark"`
	Pincode   string    `json:"pincode" db:"pincode"`
	City      string    `json:"city" db:"city"`
	State     string    `json:"state" db:"state"`
	Type      string    `json:"type" db:"type"`
	IsDefault bool      `json:"isDefault" db:"is_default"`
}

type Pincode struct {
	Pincode      string `json:"pincode" db:"pincode"`
	District     string `json:"district" db:"district"`
	State        string `json:"state" db:"state"`
	GSTStateCode string `json:"gstStateCode" db:"gst_state_code"`
	Serviceable  bool   `json:"serviceable" db:"serviceable"`
	CODAllowed   bool   `json:"codAllowed" db:"cod_allowed"`
}

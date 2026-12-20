package model

import (
	"time"

	"github.com/google/uuid"
)

const (
	ReviewPending  = "pending"
	ReviewApproved = "approved"
	ReviewRejected = "rejected"

	GrievanceOpen       = "open"
	GrievanceInProgress = "in_progress"
	GrievanceResolved   = "resolved"
)

// Review as shoppers see it: first name only.
type Review struct {
	ID         uuid.UUID `json:"id" db:"id"`
	Rating     int       `json:"rating" db:"rating"`
	Title      *string   `json:"title" db:"title"`
	Body       *string   `json:"body" db:"body"`
	Fit        *string   `json:"fit" db:"fit"` // runs_small, true_to_size, runs_large
	SizeBought *string   `json:"sizeBought" db:"size_bought"`
	Photos     []string  `json:"photos" db:"photos"`
	AuthorName string    `json:"authorName" db:"author_name"`
	Reply      *string   `json:"reply" db:"reply"`
	CreatedAt  time.Time `json:"createdAt" db:"created_at"`
	Total      int       `json:"-" db:"total"`
}

// AdminReview adds what moderators need.
type AdminReview struct {
	Review
	Status        string    `json:"status" db:"status"`
	ProductID     uuid.UUID `json:"productId" db:"product_id"`
	ProductName   string    `json:"productName" db:"product_name"`
	CustomerPhone string    `json:"customerPhone,omitempty" db:"customer_phone"`
}

type ReviewSummary struct {
	RatingAvg   float64        `json:"ratingAvg"`
	RatingCount int            `json:"ratingCount"`
	Stars       map[string]int `json:"stars"` // "1".."5" → count
	Fit         map[string]int `json:"fit"`   // runs_small / true_to_size / runs_large → count
}

type ReviewPage struct {
	PaginatedResponse[Review]
	Summary ReviewSummary `json:"summary"`
}

// ---- content ----

type Page struct {
	Base
	Slug        string `json:"slug" db:"slug"`
	Title       string `json:"title" db:"title"`
	Body        string `json:"body" db:"body"` // Markdown
	IsPublished bool   `json:"isPublished" db:"is_published"`
}

type Banner struct {
	Base
	Title          string     `json:"title" db:"title"`
	ImageURL       string     `json:"imageUrl" db:"image_url"`
	MobileImageURL *string    `json:"mobileImageUrl" db:"mobile_image_url"`
	LinkURL        *string    `json:"linkUrl" db:"link_url"`
	Position       int        `json:"position" db:"position"`
	StartsAt       *time.Time `json:"startsAt" db:"starts_at"`
	EndsAt         *time.Time `json:"endsAt" db:"ends_at"`
	IsActive       bool       `json:"isActive" db:"is_active"`
}

type Collection struct {
	Base
	Slug         string      `json:"slug" db:"slug"`
	Name         string      `json:"name" db:"name"`
	Description  *string     `json:"description" db:"description"`
	ImageURL     *string     `json:"imageUrl" db:"image_url"`
	IsActive     bool        `json:"isActive" db:"is_active"`
	ShowOnHome   bool        `json:"showOnHome" db:"show_on_home"`
	Position     int         `json:"position" db:"position"`
	ProductIDs   []uuid.UUID `json:"productIds,omitempty" db:"product_ids"` // admin only, in display order
	ProductCount int         `json:"productCount" db:"product_count"`
}

type HomeCollection struct {
	Collection
	Products []ProductCard `json:"products"`
}

type Home struct {
	Banners     []Banner         `json:"banners"`
	Collections []HomeCollection `json:"collections"`
}

// ---- grievances ----

type Grievance struct {
	Base
	Number      string     `json:"number" db:"number"`
	Name        string     `json:"name" db:"name"`
	Phone       string     `json:"phone" db:"phone"`
	Email       *string    `json:"email" db:"email"`
	OrderNumber *string    `json:"orderNumber" db:"order_number"`
	Category    string     `json:"category" db:"category"`
	Message     string     `json:"message" db:"message"`
	Status      string     `json:"status" db:"status"`
	Resolution  *string    `json:"resolution" db:"resolution"`
	StaffNotes  *string    `json:"staffNotes,omitempty" db:"staff_notes"`
	ResolvedAt  *time.Time `json:"resolvedAt" db:"resolved_at"`
	DueAt       time.Time  `json:"dueAt" db:"-"`
	Overdue     bool       `json:"overdue" db:"-"`
	Total       int        `json:"-" db:"total"`
}

// GrievanceStatus is what the public tracking lookup shows.
type GrievanceStatus struct {
	Number     string     `json:"number"`
	Status     string     `json:"status"`
	Resolution *string    `json:"resolution"`
	CreatedAt  time.Time  `json:"createdAt"`
	DueAt      time.Time  `json:"dueAt"`
	ResolvedAt *time.Time `json:"resolvedAt"`
}

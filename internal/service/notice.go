package service

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"reet/backend/internal/errs"
	"reet/backend/internal/lib/job"
	"reet/backend/internal/repository"
	"reet/backend/internal/server"
)

// Message is one customer notice: an SMS from a DLT template (skipped while the template ID is
// unset) and an email when the customer has an address.
type Message struct {
	Kind        string // back_in_stock, cart_reminder, grievance
	Phone       string
	SMSTemplate string
	SMSVars     map[string]string
	Email, Name *string
	Subject     string
	Body        string
	Link        string
	LinkText    string
	Footer      string
}

// NoticeService sends back-in-stock alerts and abandoned-bag reminders, and delivers any Message.
type NoticeService struct {
	server *server.Server
	repos  *repository.Repositories
	// Send delivers a message through background jobs; tests swap it.
	Send func(ctx context.Context, m Message)
}

func NewNoticeService(s *server.Server, repos *repository.Repositories) *NoticeService {
	n := &NoticeService{server: s, repos: repos}
	n.Send = n.enqueue
	return n
}

// WatchStock asks for an alert when a sold-out size is back.
func (s *NoticeService) WatchStock(ctx context.Context, userID, variantID uuid.UUID) error {
	stock, err := s.repos.Notices.VariantStock(ctx, variantID)
	if err != nil {
		return notFound(err, "Product variant")
	}
	if stock > 0 {
		return errs.NewConflictError("IN_STOCK", "This size is in stock: add it to your bag")
	}
	return s.repos.Notices.WatchStock(ctx, userID, variantID)
}

const sweepBatch = 500

// SendStockAlerts tells everyone waiting on a size that is back in stock. It returns how many went out.
func (s *NoticeService) SendStockAlerts(ctx context.Context) (int, error) {
	alerts, err := s.repos.Notices.ClaimStockAlerts(ctx, sweepBatch)
	for _, a := range alerts {
		s.Send(ctx, Message{Kind: "back_in_stock", Phone: a.Phone, Email: a.Email, Name: a.Name,
			SMSTemplate: s.server.Config.SMS.BackInStockTemplateID,
			SMSVars:     map[string]string{"product": a.Product, "size": a.Size},
			Subject:     a.Product + " is back in stock",
			Body: fmt.Sprintf("Good news: %s (%s, size %s) is back in stock. Popular sizes sell out fast, so grab yours soon.",
				a.Product, a.Color, a.Size),
			Link: s.link("/products/" + a.Slug), LinkText: "Shop now"})
	}
	return len(alerts), err
}

// SendCartReminders nudges opted-in customers about items left in the bag. Promotional SMS may
// only go out 10am to 9pm (TRAI), so outside those hours it sends nothing and later runs catch up.
func (s *NoticeService) SendCartReminders(ctx context.Context, now time.Time) (int, error) {
	if h := now.In(ist).Hour(); h < 10 || h >= 21 {
		return 0, nil
	}
	due, err := s.repos.Notices.ClaimCartReminders(ctx, sweepBatch)
	for _, d := range due {
		items := strconv.Itoa(d.Items) + " items"
		if d.Items == 1 {
			items = "1 item"
		}
		s.Send(ctx, Message{Kind: "cart_reminder", Phone: d.Phone, Email: d.Email, Name: d.Name,
			SMSTemplate: s.server.Config.SMS.CartReminderTemplateID,
			SMSVars:     map[string]string{"items": strconv.Itoa(d.Items)},
			Subject:     "You left something in your bag",
			Body:        "You left " + items + " in your Reet bag. They're still available, but stock is limited.",
			Link:        s.link("/bag"), LinkText: "View your bag",
			Footer: "You're getting this because you agreed to offers and updates from Reet. " +
				"Turn them off any time in your account."})
	}
	return len(due), err
}

// Run sends both kinds every interval until ctx ends. Safe on several servers: each alert and
// reminder is claimed in the database before it is sent.
func (s *NoticeService) Run(ctx context.Context, every time.Duration) {
	log := s.server.Logger
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := s.SendStockAlerts(ctx); err != nil {
			log.Error().Err(err).Msg("back-in-stock sweep")
		} else if n > 0 {
			log.Info().Int("sent", n).Msg("back-in-stock alerts")
		}
		if n, err := s.SendCartReminders(ctx, time.Now()); err != nil {
			log.Error().Err(err).Msg("bag reminder sweep")
		} else if n > 0 {
			log.Info().Int("sent", n).Msg("bag reminders")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *NoticeService) link(path string) string {
	if base := s.server.Config.Primary.StorefrontURL; base != "" {
		return base + path
	}
	return ""
}

func (s *NoticeService) enqueue(ctx context.Context, m Message) {
	log := s.server.Logger.With().Str("kind", m.Kind).Logger()
	if s.server.Job == nil {
		log.Warn().Msg("notice skipped: job service not running")
		return
	}
	if m.SMSTemplate != "" {
		task, err := job.NewSMSTask(job.SMSPayload{Phone: m.Phone, TemplateID: m.SMSTemplate, Vars: m.SMSVars}, false)
		if err == nil {
			_, err = s.server.Job.Client.EnqueueContext(ctx, task)
		}
		if err != nil {
			log.Error().Err(err).Msg("enqueue notice sms")
		}
	}
	if m.Email != nil && *m.Email != "" {
		p := job.NoticeEmailPayload{To: *m.Email, Subject: m.Subject, Body: m.Body, Link: m.Link,
			LinkText: m.LinkText, Footer: m.Footer}
		if m.Name != nil {
			p.Name = *m.Name
		}
		task, err := job.NewNoticeEmailTask(p)
		if err == nil {
			_, err = s.server.Job.Client.EnqueueContext(ctx, task)
		}
		if err != nil {
			log.Error().Err(err).Msg("enqueue notice email")
		}
	}
}

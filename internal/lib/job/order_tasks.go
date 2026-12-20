package job

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
)

const TaskOrderEmail = "email:order_status"

type OrderEmailPayload struct {
	To          string `json:"to"`
	Name        string `json:"name"`
	OrderNumber string `json:"order_number"`
	Status      string `json:"status"` // as the customer reads it, e.g. "out for delivery"
	Total       string `json:"total"`
	TrackingURL string `json:"tracking_url"`
	Note        string `json:"note"` // extra line, e.g. refund details
}

func NewOrderEmailTask(p OrderEmailPayload) (*asynq.Task, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TaskOrderEmail, payload, asynq.Queue("default"), asynq.MaxRetry(5), asynq.Timeout(30*time.Second)), nil
}

func (j *JobService) handleOrderEmailTask(_ context.Context, t *asynq.Task) error {
	var p OrderEmailPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("unmarshal order email payload: %w", err)
	}
	if err := emailClient.SendOrderStatusEmail(p.To, p.Name, p.OrderNumber, p.Status, p.Total, p.TrackingURL, p.Note); err != nil {
		j.logger.Error().Err(err).Str("order", p.OrderNumber).Msg("failed to send order email")
		return err
	}
	return nil
}

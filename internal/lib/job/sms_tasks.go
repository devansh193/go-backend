package job

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
)

const TaskSMS = "sms:send"

type SMSPayload struct {
	Phone      string            `json:"phone"`
	TemplateID string            `json:"template_id"`
	Vars       map[string]string `json:"vars"`
}

// NewSMSTask builds an SMS job. OTPs go on the critical queue with few retries
// (a late OTP is useless); other messages use the default queue.
func NewSMSTask(p SMSPayload, critical bool) (*asynq.Task, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	if critical {
		return asynq.NewTask(TaskSMS, payload, asynq.Queue("critical"), asynq.MaxRetry(2), asynq.Timeout(15*time.Second)), nil
	}
	return asynq.NewTask(TaskSMS, payload, asynq.Queue("default"), asynq.MaxRetry(5), asynq.Timeout(30*time.Second)), nil
}

func (j *JobService) handleSMSTask(ctx context.Context, t *asynq.Task) error {
	var p SMSPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("unmarshal sms payload: %w", err)
	}
	if err := smsClient.Send(ctx, p.Phone, p.TemplateID, p.Vars); err != nil {
		j.logger.Error().Err(err).Str("template", p.TemplateID).Msg("failed to send sms")
		return err
	}
	return nil
}

// Package sms sends DLT-registered template SMS through MSG91's Flow API.
package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"reet/backend/internal/config"
)

const flowURL = "https://control.msg91.com/api/v5/flow"

type Client struct {
	cfg    config.SMSConfig
	env    string
	http   *http.Client
	logger *zerolog.Logger
}

func NewClient(cfg *config.Config, logger *zerolog.Logger) *Client {
	return &Client{
		cfg:    cfg.SMS,
		env:    cfg.Primary.Env,
		http:   &http.Client{Timeout: 10 * time.Second},
		logger: logger,
	}
}

// Send delivers templateID to phone (+91XXXXXXXXXX) with the template's variables.
// In local env without an auth key the message is only logged.
func (c *Client) Send(ctx context.Context, phone, templateID string, vars map[string]string) error {
	if c.cfg.MSG91AuthKey == "" && c.env == "local" {
		c.logger.Info().Str("phone", phone).Str("template", templateID).Interface("vars", vars).Msg("SMS (local, not sent)")
		return nil
	}

	recipient := map[string]string{"mobiles": strings.TrimPrefix(phone, "+")}
	for k, v := range vars {
		recipient[k] = v
	}
	body, err := json.Marshal(map[string]any{
		"template_id": templateID,
		"short_url":   "0",
		"recipients":  []map[string]string{recipient},
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, flowURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authkey", c.cfg.MSG91AuthKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("msg91 request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("msg91 returned %d", resp.StatusCode)
	}
	return nil
}

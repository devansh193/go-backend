package email

func (c *Client) SendWelcomeEmail(to, firstName string) error {
	data := map[string]string{
		"UserFirstName": firstName,
	}

	return c.SendEmail(
		to,
		"Welcome to Reet!",
		TemplateWelcome,
		data,
	)
}

// SendOrderStatusEmail tells the customer where their order is.
func (c *Client) SendOrderStatusEmail(to, name, orderNumber, status, total, trackingURL, note string) error {
	return c.SendEmail(to, "Your Reet order "+orderNumber+" is "+status, TemplateOrderStatus, map[string]string{
		"Name": name, "OrderNumber": orderNumber, "Status": status, "Total": total, "TrackingURL": trackingURL, "Note": note,
	})
}

// SendNoticeEmail is a one-paragraph message with an optional link and small print.
func (c *Client) SendNoticeEmail(to, subject, name, body, link, linkText, footer string) error {
	return c.SendEmail(to, subject, TemplateNotice, map[string]string{
		"Name": name, "Body": body, "Link": link, "LinkText": linkText, "Footer": footer,
	})
}

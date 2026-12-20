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

package email

type Template string

const (
	TemplateWelcome     Template = "welcome"
	TemplateOrderStatus Template = "order_status"
	TemplateNotice      Template = "notice"
)

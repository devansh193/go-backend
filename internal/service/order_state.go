package service

import (
	"fmt"
	"time"

	"reet/backend/internal/model"
)

// orderTransitions lists where an order may go next. Cancelling restocks, so it stops once
// the parcel has left (packed is the last chance).
var orderTransitions = map[string][]string{
	model.OrderPlaced:         {model.OrderConfirmed, model.OrderCancelled},
	model.OrderConfirmed:      {model.OrderPacked, model.OrderCancelled},
	model.OrderPacked:         {model.OrderShipped, model.OrderCancelled},
	model.OrderShipped:        {model.OrderOutForDelivery, model.OrderDelivered, model.OrderRTO},
	model.OrderOutForDelivery: {model.OrderDelivered, model.OrderRTO},
	model.OrderRTO:            {model.OrderRTOReceived},
}

func canMove(from, to string) bool {
	for _, next := range orderTransitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

// customerCanCancel: shoppers may cancel until the order is packed.
func customerCanCancel(status string) bool {
	return status == model.OrderPlaced || status == model.OrderConfirmed
}

// statusText is how a status reads in messages to the customer.
var statusText = map[string]string{
	model.OrderPlaced:         "received",
	model.OrderConfirmed:      "confirmed",
	model.OrderShipped:        "shipped",
	model.OrderOutForDelivery: "out for delivery",
	model.OrderDelivered:      "delivered",
	model.OrderCancelled:      "cancelled",
}

var ist = time.FixedZone("IST", 5*3600+1800)

// financialYear is the Indian financial year (April-March) of t, e.g. "26-27".
func financialYear(t time.Time) string {
	t = t.In(ist)
	y := t.Year()
	if t.Month() < time.April {
		y--
	}
	return fmt.Sprintf("%02d-%02d", y%100, (y+1)%100)
}

func invoiceNumber(fy string, n int64) string {
	return fmt.Sprintf("RT/%s/%06d", fy, n)
}

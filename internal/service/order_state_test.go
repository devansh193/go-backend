package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"reet/backend/internal/model"
)

func TestOrderTransitions(t *testing.T) {
	all := []string{model.OrderPlaced, model.OrderConfirmed, model.OrderPacked, model.OrderShipped,
		model.OrderOutForDelivery, model.OrderDelivered, model.OrderCancelled, model.OrderRTO, model.OrderRTOReceived}
	allowed := map[[2]string]bool{
		{"placed", "confirmed"}: true, {"placed", "cancelled"}: true,
		{"confirmed", "packed"}: true, {"confirmed", "cancelled"}: true,
		{"packed", "shipped"}: true, {"packed", "cancelled"}: true,
		{"shipped", "out_for_delivery"}: true, {"shipped", "delivered"}: true, {"shipped", "rto"}: true,
		{"out_for_delivery", "delivered"}: true, {"out_for_delivery", "rto"}: true,
		{"rto", "rto_received"}: true,
	}
	for _, from := range all {
		for _, to := range all {
			assert.Equal(t, allowed[[2]string{from, to}], canMove(from, to), "%s → %s", from, to)
		}
	}
	assert.True(t, customerCanCancel("confirmed"))
	assert.False(t, customerCanCancel("packed"))
}

func TestFinancialYear(t *testing.T) {
	assert.Equal(t, "25-26", financialYear(time.Date(2026, 3, 31, 18, 29, 0, 0, time.UTC))) // 23:59 IST, 31 Mar
	assert.Equal(t, "26-27", financialYear(time.Date(2026, 3, 31, 18, 30, 0, 0, time.UTC))) // 00:00 IST, 1 Apr
	assert.Equal(t, "99-00", financialYear(time.Date(2100, 1, 1, 0, 0, 0, 0, ist)))
	assert.Equal(t, "RT/26-27/000042", invoiceNumber("26-27", 42))
	assert.LessOrEqual(t, len(invoiceNumber("26-27", 9999999)), 16, "GST caps invoice numbers at 16 characters")
}

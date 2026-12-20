package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"reet/backend/internal/model"
)

func TestReturnShareAddsUpToTheLine(t *testing.T) {
	// 3 pieces, coupon-discounted and taxed intra-state: amounts that don't split evenly.
	it := model.OrderItem{Qty: 3, TotalPaise: 242729, CGSTPaise: 5779, SGSTPaise: 5780, TaxableValuePaise: 231170}
	for _, parts := range [][]int{{1, 1, 1}, {2, 1}, {1, 2}, {3}} {
		var sum model.ReturnItem
		already := 0
		for _, q := range parts {
			s := returnShare(it, already, q)
			assert.Equal(t, s.TotalPaise, s.TaxableValuePaise+s.CGSTPaise+s.SGSTPaise+s.IGSTPaise, "each share balances")
			sum.TotalPaise += s.TotalPaise
			sum.CGSTPaise += s.CGSTPaise
			sum.SGSTPaise += s.SGSTPaise
			sum.TaxableValuePaise += s.TaxableValuePaise
			already += q
		}
		assert.Equal(t, it.TotalPaise, sum.TotalPaise, "%v", parts)
		assert.Equal(t, it.CGSTPaise, sum.CGSTPaise, "%v", parts)
		assert.Equal(t, it.SGSTPaise, sum.SGSTPaise, "%v", parts)
		assert.Equal(t, it.TaxableValuePaise, sum.TaxableValuePaise, "%v", parts)
	}
	assert.Equal(t, int64(80909), returnShare(it, 0, 1).TotalPaise)
}

func TestReturnTransitionsAndWindow(t *testing.T) {
	assert.True(t, canMoveReturn(model.ReturnApproved, model.ReturnReceived), "customer sent it back themselves")
	assert.False(t, canMoveReturn(model.ReturnRequested, model.ReturnQCPassed))
	assert.False(t, canMoveReturn(model.ReturnQCPassed, model.ReturnRefunded), "refunds go through Refund, with a UTR")
	assert.False(t, canMoveReturn(model.ReturnRejected, model.ReturnApproved))

	delivered := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	o := &model.Order{Status: model.OrderDelivered, DeliveredAt: &delivered, PaymentMethod: "cod"}
	assert.Equal(t, delivered.AddDate(0, 0, 7), *returnUntil(o, 7))
	assert.Nil(t, returnUntil(o, 0), "returns switched off")
	o.PaymentMethod = model.PaymentExchange
	assert.Nil(t, returnUntil(o, 7), "replacement orders can't be returned")
	o.PaymentMethod, o.Status = "cod", model.OrderShipped
	assert.Nil(t, returnUntil(o, 7))
	assert.Equal(t, "CN/26-27/000042", creditNoteNumber("26-27", 42))
}

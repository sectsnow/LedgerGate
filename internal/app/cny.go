package app

import (
	"context"
	"math"
	"math/big"
	"net/http"
	"strings"
	"time"
)

// CNYRate 表示购买一个站内美元所需的人民币，不参与模型定价或密钥预算。
type CNYQuote struct {
	CNYRate  *float64 `json:"cny_rate"`
	CNYStale bool     `json:"cny_stale" gorm:"not null;default:false"`
	UsedCNY  *float64 `json:"used_cny"`
	TodayCNY *float64 `json:"today_cny"`
}

type CNYTotals struct {
	CNYMicros  int64 `json:"cny_micros" gorm:"not null;default:0"`
	CNYKnown   int64 `json:"cny_known" gorm:"not null;default:0"`
	CNYPartial int64 `json:"cny_partial" gorm:"not null;default:0"`
}

const cnyCollectionWarning = "人民币成本比例采集失败"

const cnySums = `COALESCE(SUM(cny_micros),0) AS cny_micros, COALESCE(SUM(cny_known),0) AS cny_known, COALESCE(SUM(cny_partial),0) AS cny_partial`

func validCNYRate(rate *float64) bool {
	return rate != nil && *rate >= 0.000001 && *rate <= 1_000_000
}

func (account Account) validCNYConfig() bool {
	if account.CNYMode == "" {
		return account.PaymentCurrency == ""
	}
	if !strings.EqualFold(strings.TrimSpace(account.Currency), "USD") {
		return false
	}
	switch account.CNYMode {
	case "auto":
		return account.Kind != brickCatKind && account.PaymentCurrency == "CNY"
	case "manual":
		return validCNYRate(account.CNYRate) && (account.PaymentCurrency == "" || account.PaymentCurrency == "USD" || account.PaymentCurrency == "CNY")
	}
	return false
}

func (account *Account) resetCNYCollection() {
	if account.CNYMode != "manual" {
		account.CNYRate = nil
	}
	account.TodayCNY, account.UsedCNY, account.CNYStale = nil, nil, false
}

func (a *App) fetchCNYRate(parent context.Context, account *Account) *float64 {
	if account.PaymentCurrency != "CNY" {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var rate float64
	if account.Kind == "newapi" {
		data, _, err := a.doAccountRequest(ctx, account, http.MethodGet, "/api/status", nil)
		if err != nil {
			return nil
		}
		// price 是基础充值单价，usd_exchange_rate 仅用于金额展示。
		rate, _ = number(obj(data)["price"])
	} else {
		data, _, err := a.accountRequest(ctx, account, http.MethodGet, "/api/v1/payment/checkout-info", nil)
		if err != nil || obj(data)["balance_disabled"] == true {
			return nil
		}
		hasCNY := false
		for _, method := range obj(obj(data)["methods"]) {
			if strings.EqualFold(str(obj(method)["currency"]), "CNY") {
				hasCNY = true
				break
			}
		}
		multiplier, ok := number(obj(data)["balance_recharge_multiplier"])
		if !hasCNY || !ok || multiplier <= 0 {
			return nil
		}
		// 充值倍率表示每支付一元到账的站内美元数。
		rate = 1 / multiplier
	}
	if !validCNYRate(&rate) {
		return nil
	}
	return &rate
}

func convertedCNY(value, rate *float64) *float64 {
	if value == nil || !validCNYRate(rate) {
		return nil
	}
	amount := *value * *rate
	if math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil
	}
	return &amount
}

// 上游返回累计值。调价后只换算新增消费，跨日或计数回退时重新开始。
func collectedCNY(previous, previousCNY, current, rate *float64) *float64 {
	if previousCNY != nil && previous != nil && current != nil && *current >= *previous {
		delta := *current - *previous
		if delta == 0 {
			return previousCNY
		}
		if value := convertedCNY(&delta, rate); value != nil {
			return sumKnown(previousCNY, *value)
		}
		return nil
	}
	return convertedCNY(current, rate)
}

func cnyCost(micros int64, rate *float64) *int64 {
	if micros < 0 || !validCNYRate(rate) {
		return nil
	}
	cost := roundedRequestCost(big.NewInt(micros), 1, rate)
	if cost == math.MaxInt64 {
		return nil
	}
	return &cost
}

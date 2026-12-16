package app

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestSettlementAndResponsesAcrossRestart(t *testing.T) {
	config := Config{DataDir: t.TempDir(), AdminPassword: "test-password-12345"}
	a, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if a != nil {
			if err := a.Close(); err != nil {
				t.Error(err)
			}
		}
	}()
	key := APIKey{Name: "restart", Enabled: true}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	log := RequestLog{RequestID: "req_restart", KeyID: key.ID, ChannelID: 1, Model: "test-model", Status: 200, CostStatus: "estimated", CostMicros: 600, CreatedAt: now}
	if err := a.enqueueAccountingRetry(log, nil); err != nil {
		t.Fatal(err)
	}
	item := candidate{Route: Route{ChannelID: 1, Model: "upstream"}, Channel: Channel{ID: 1, Protocol: "responses", APIKey: a.seal("test-only")}}
	if err := saveResponsesRoute(a.DB, key.ID, log.Model, responsesRouteInput{}, completion{ID: "resp_restart", ConversationID: "conv_restart"}, item, "responses", now); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []responsesRouteInput{{PreviousID: "resp_restart"}, {ConversationID: "conv_restart"}} {
		owner, err := lookupResponsesRoute(a.DB, key.ID, log.Model, input, time.Now())
		if err != nil || owner == nil || owner.ChannelID != 1 || owner.ChannelFingerprint != responsesChannelFingerprint(item.Channel) {
			t.Fatalf("route lost after restart: %+v, %v", owner, err)
		}
	}
	for round := range 2 {
		if round > 0 {
			if err := a.enqueueAccountingRetry(log, nil); err != nil {
				t.Fatal(err)
			}
		}
		if err := a.retryAccounting(context.Background()); err != nil {
			t.Fatal(err)
		}
		var stored APIKey
		if err := a.DB.First(&stored, key.ID).Error; err != nil || stored.UsedMicros != 600 {
			t.Fatalf("round %d debit: %d, %v", round, stored.UsedMicros, err)
		}
		var day KeyUsageDay
		if err := a.DB.First(&day, "key_id = ?", key.ID).Error; err != nil || day.CostMicros != 600 || day.Requests != 1 {
			t.Fatalf("round %d key day: %+v, %v", round, day, err)
		}
		var count int64
		if err := a.DB.Model(&AccountingRetry{}).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("pending: %d, %v", count, err)
		}
	}
}

func TestAccountingRetryRotatesPoisonedBatch(t *testing.T) {
	a := testApp(t)
	now := time.Now()
	batch := make([]AccountingRetry, accountingBatchSize)
	for idx := range batch {
		batch[idx] = AccountingRetry{RequestID: fmt.Sprintf("bad_%03d", idx), Payload: "{}", QueuedAt: now.Add(-time.Hour)}
	}
	if err := a.DB.Create(&batch).Error; err != nil {
		t.Fatal(err)
	}
	log := RequestLog{RequestID: "req_valid", Status: 200, CreatedAt: now, CostStatus: "estimated", CostMicros: 5}
	if err := a.enqueueAccountingRetry(log, nil); err != nil {
		t.Fatal(err)
	}
	for round := range 2 {
		if err := a.retryAccounting(t.Context()); err == nil {
			t.Fatal("missing error for corrupt batch")
		}
		var count int64
		if err := a.DB.Model(&AccountingReceipt{}).Count(&count).Error; err != nil || count != int64(round) {
			t.Fatalf("round %d receipts %d, %v", round, count, err)
		}
	}
	var pending int64
	if err := a.DB.Model(&AccountingRetry{}).Count(&pending).Error; err != nil || pending != accountingBatchSize {
		t.Fatal("corrupt snapshots should remain pending", pending, err)
	}
}

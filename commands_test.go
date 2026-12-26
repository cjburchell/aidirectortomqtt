package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	logger "github.com/cjburchell/uatu-go"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type subscriptionToken struct {
	mqtt.Token
	result map[string]byte
}

func (t subscriptionToken) WaitTimeout(time.Duration) bool { return true }
func (t subscriptionToken) Error() error                   { return nil }
func (t subscriptionToken) Result() map[string]byte        { return t.result }

type testSubscriber struct {
	mqtt.Client
	open       atomic.Bool
	reject     atomic.Bool
	registered chan mqtt.MessageHandler
}

func (c *testSubscriber) IsConnectionOpen() bool { return c.open.Load() }
func (c *testSubscriber) SubscribeMultiple(topics map[string]byte, handler mqtt.MessageHandler) mqtt.Token {
	result := make(map[string]byte)
	for topic, qos := range topics {
		if c.reject.Load() {
			qos = 128
		}
		result[topic] = qos
	}
	c.registered <- handler
	return subscriptionToken{result: result}
}

type commandMessage struct {
	mqtt.Message
	topic    string
	payload  string
	retained bool
}

func (m commandMessage) Topic() string   { return m.topic }
func (m commandMessage) Payload() []byte { return []byte(m.payload) }
func (m commandMessage) Retained() bool  { return m.retained }

func TestRestoreSubscriptionsAndCommandRecovery(t *testing.T) {
	log := logger.Create(logger.Settings{})
	var calls atomic.Int32
	var fail atomic.Bool
	var slow atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if slow.Load() {
			time.Sleep(250 * time.Millisecond)
			return
		}
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"response_status":true}`)
	}))
	defer server.Close()
	client := &testSubscriber{registered: make(chan mqtt.MessageHandler, 8)}
	client.open.Store(true)
	connected := make(chan struct{}, 1)
	refresh := make(chan struct{}, 1)
	handler := commandHandler(http.Client{Timeout: 100 * time.Millisecond}, log, strings.TrimPrefix(server.URL, "http://"), refresh)
	done := make(chan struct{})
	go func() {
		defer close(done)
		restoreSubscriptions(client, log, connected, refresh, handler)
	}()
	defer func() { client.open.Store(false); close(connected); <-done }()
	waitRegistered := func() mqtt.MessageHandler {
		t.Helper()
		select {
		case callback := <-client.registered:
			return callback
		case <-time.After(3 * time.Second):
			t.Fatal("subscription registration did not occur")
		}
		return nil
	}
	waitRefresh := func() {
		t.Helper()
		select {
		case <-refresh:
		case <-time.After(3 * time.Second):
			t.Fatal("refresh not requested")
		}
	}
	message := commandMessage{topic: "aimqtt/director/tank/1/group/2/device/3/manualModeCommand", payload: "ON"}
	for cycle := 0; cycle < 3; cycle++ {
		client.open.Store(false)
		client.open.Store(true)
		connected <- struct{}{}
		callback := waitRegistered()
		waitRefresh()
		callback(client, message)
		waitRefresh()
	}
	if calls.Load() != 3 {
		t.Fatalf("got %d controller calls, want 3", calls.Load())
	}

	client.reject.Store(true)
	connected <- struct{}{}
	waitRegistered()
	client.reject.Store(false)
	callback := waitRegistered()
	waitRefresh()

	message.retained = true
	callback(client, message)
	if calls.Load() != 3 {
		t.Fatal("retained command was executed")
	}
	message.retained = false
	fail.Store(true)
	callback(client, message)
	waitRefresh()
	fail.Store(false)
	slow.Store(true)
	callback(client, message)
	waitRefresh()
	slow.Store(false)
	callback(client, message)
	waitRefresh()
	if calls.Load() != 6 {
		t.Fatalf("got %d controller calls, want 6", calls.Load())
	}
}

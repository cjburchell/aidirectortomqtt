package aimqtt

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"gitlab.com/cjburchell/aidirectortomqtt/AquaIllumination"
)

type discoveryClient struct {
	mqtt.Client
	lights map[string][]byte
}

func (c *discoveryClient) Publish(topic string, _ byte, _ bool, payload interface{}) mqtt.Token {
	if strings.HasPrefix(topic, "homeassistant/light/") {
		c.lights[topic] = payload.([]byte)
	}
	return successfulPublish{}
}

type successfulPublish struct{ mqtt.Token }

func (successfulPublish) Wait() bool   { return true }
func (successfulPublish) Error() error { return nil }
func (successfulPublish) Done() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

func TestHydraLightDiscovery(t *testing.T) {
	channels := []struct{ id, name string }{
		{"uv", "Uv"}, {"violet", "Violet"}, {"deep_blue", "Deep Blue"},
		{"royal", "Royal"}, {"green", "Green"}, {"deep_red", "Deep Red"},
		{"cool_white", "Cool White"},
	}

	for _, fixture := range []struct {
		id    int
		model string
	}{
		{117000000, "Hydra"},
		{118000000, "Hydra 52"},
	} {
		t.Run(fixture.model, func(t *testing.T) {
			var tank AquaIllumination.AiTank
			if err := json.Unmarshal([]byte(`{"tank_id":3,"tank_name":"Reef","groups":[{"group_id":7}]}`), &tank); err != nil {
				t.Fatal(err)
			}
			colors := AquaIllumination.AiColors{}
			for _, channel := range channels {
				colors.Colors = append(colors.Colors, AquaIllumination.AiColor{Color: channel.id})
			}
			director := AquaIllumination.Director{
				Name: "Reef Director", Version: "1.2.3",
				Tank:        map[int]AquaIllumination.AiTank{3: tank},
				Devices:     map[int]AquaIllumination.AiDevice{fixture.id: {DeviceId: fixture.id, GroupId: 7}},
				GroupColors: map[int]AquaIllumination.AiColors{7: colors},
			}
			client := &discoveryClient{lights: make(map[string][]byte)}
			var bridge AiMqtt
			bridge.UpdateHomeAssistant(director, client, nil, true)

			if len(client.lights) != len(channels) {
				t.Errorf("published %d light configs, want %d", len(client.lights), len(channels))
			}
			for _, channel := range channels {
				t.Run(channel.id, func(t *testing.T) {
					topic := fmt.Sprintf("homeassistant/light/%d/%s/config", fixture.id, channel.id)
					prefix := fmt.Sprintf("aimqtt/Reef_Director/tank/3/group/7/device/%d/%s", fixture.id, channel.id)
					deviceName := fmt.Sprintf("Reef %s %X", fixture.model, fixture.id)
					var got map[string]interface{}
					if err := json.Unmarshal(client.lights[topic], &got); err != nil {
						t.Fatalf("invalid or missing discovery JSON at %s: %v", topic, err)
					}

					for _, key := range []string{"rgb_state_topic", "rgb_command_topic"} {
						if _, exists := got[key]; exists {
							t.Errorf("unexpected discovery key %q", key)
						}
					}
					want := map[string]interface{}{
						"name":                     deviceName + " " + channel.name,
						"unique_id":                fmt.Sprintf("%d_%s_light", fixture.id, channel.id),
						"availability_topic":       "aimqtt/status",
						"payload_available":        "online",
						"payload_not_available":    "offline",
						"state_topic":              prefix + "/state",
						"command_topic":            prefix + "/toggle",
						"payload_off":              "OFF",
						"brightness_state_topic":   prefix + "/intensity",
						"brightness_command_topic": prefix + "/setintensity",
						"on_command_type":          "brightness",
						"brightness_scale":         float64(100),
						"device": map[string]interface{}{
							"identifiers":  fmt.Sprint(fixture.id),
							"name":         deviceName,
							"model":        fixture.model,
							"manufacturer": "Aqua Illumination",
							"hw_version":   "1.2.3",
						},
					}
					for key, value := range want {
						if !reflect.DeepEqual(got[key], value) {
							t.Errorf("%s = %#v, want %#v", key, got[key], value)
						}
					}
				})
			}
		})
	}
}

type concurrentPublisher struct {
	mqtt.Client
}

func (concurrentPublisher) Publish(string, byte, bool, interface{}) mqtt.Token {
	return successfulPublish{}
}

func TestConcurrentPublication(t *testing.T) {
	var bridge AiMqtt
	client := concurrentPublisher{}
	var workers sync.WaitGroup
	for index := 0; index < 20; index++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			topic := fmt.Sprintf("test/%d", index)
			bridge.PublishMQTT(client, nil, topic, "ON", true)
			bridge.publishHA(client, nil, "sensor", "device", topic, []byte("config"), true)
		}(index)
	}
	workers.Wait()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		bridge.mutex.Lock()
		count := len(bridge.data)
		bridge.mutex.Unlock()
		if count == 40 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("not all publications acknowledged")
}

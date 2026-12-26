package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	logger "github.com/cjburchell/uatu-go"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"gitlab.com/cjburchell/aidirectortomqtt/AquaIllumination"
)

var commandTopics = map[string]byte{
	"aimqtt/+/tank/+/group/+/device/+/manualModeCommand": 1,
	"aimqtt/+/tank/+/group/+/device/+/+/toggle":          1,
	"aimqtt/+/tank/+/group/+/device/+/+/setintensity":    1,
}

func registerCommands(client mqtt.Client, log logger.ILog, handler mqtt.MessageHandler) error {
	token := client.SubscribeMultiple(commandTopics, handler)
	if !token.WaitTimeout(5 * time.Second) {
		return fmt.Errorf("subscription acknowledgement timed out")
	}
	if err := token.Error(); err != nil {
		return err
	}
	result, ok := token.(interface{ Result() map[string]byte })
	if !ok {
		return fmt.Errorf("missing subscription acknowledgement")
	}
	granted := result.Result()
	for topic := range commandTopics {
		qos, exists := granted[topic]
		if !exists || qos > 1 {
			return fmt.Errorf("subscription rejected or missing: topic=%s", topic)
		}
		log.Printf("Subscription registered topic=%s qos=%d", topic, qos)
	}
	return nil
}

func requestRefresh(refresh chan<- struct{}) {
	select {
	case refresh <- struct{}{}:
	default:
	}
}

func restoreSubscriptions(client mqtt.Client, log logger.ILog, connected <-chan struct{}, refresh chan<- struct{}, handler mqtt.MessageHandler) {
	for range connected {
		for client.IsConnectionOpen() {
			if err := registerCommands(client, log, handler); err != nil {
				log.Errorf(err, "MQTT subscription registration failed; retrying")
				time.Sleep(time.Second)
				continue
			}
			requestRefresh(refresh)
			break
		}
	}
}

func commandHandler(client http.Client, log logger.ILog, host string, refresh chan<- struct{}) mqtt.MessageHandler {
	var mutex sync.Mutex
	return func(_ mqtt.Client, message mqtt.Message) {
		topic := message.Topic()
		if message.Retained() {
			log.Warnf("Ignoring retained command topic=%s", topic)
			return
		}
		log.Printf("Received command topic=%s", topic)
		mutex.Lock()
		defer mutex.Unlock()

		tokens := strings.Split(topic, "/")
		if len(tokens) != 9 && len(tokens) != 10 {
			log.Warnf("Invalid command topic=%s", topic)
			return
		}
		groupID, err := strconv.Atoi(tokens[5])
		if err != nil {
			log.Warnf("Invalid command group topic=%s", topic)
			return
		}
		payload := string(message.Payload())
		switch tokens[len(tokens)-1] {
		case "manualModeCommand":
			err = AquaIllumination.SetManualMode(groupID, payload == "ON", client, log, host)
		case "toggle":
			err = AquaIllumination.ToggleLight(groupID, tokens[8], payload == "ON", client, log, host)
		case "setintensity":
			err = AquaIllumination.SetIntensity(groupID, tokens[8], payload, client, log, host)
		default:
			return
		}
		if err != nil {
			log.Errorf(err, "Command execution failed topic=%s", topic)
		} else {
			log.Printf("Command execution acknowledged topic=%s", topic)
		}
		requestRefresh(refresh)
	}
}

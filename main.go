package main

import (
	"fmt"
	"github.com/cjburchell/tools-go/env"
	logger "github.com/cjburchell/uatu-go"
	"github.com/eclipse/paho.mqtt.golang"
	"gitlab.com/cjburchell/aidirectortomqtt/AquaIllumination"
	"gitlab.com/cjburchell/aidirectortomqtt/aimqtt"
	appSettings "gitlab.com/cjburchell/aidirectortomqtt/settings"
	"net/http"
	"os"
	"os/signal"

	"syscall"
	"time"
)
import "github.com/cjburchell/settings-go"

func main() {
	set := settings.Get(env.Get("ConfigFile", ""))
	log := logger.Create(logger.Settings{
		MinLogLevel:  logger.GetLogLevel(set.Get("MinLogLevel", logger.INFO.Text)),
		ServiceName:  "AI Director to MQTT",
		LogToConsole: true,
		UseHTTP:      false,
		UsePubSub:    false,
	})
	log.Printf("Starting Up!")
	appConfig := appSettings.Get(set)

	var client = http.Client{Timeout: 10 * time.Second}
	var queue aimqtt.AiMqtt
	connected := make(chan struct{}, 1)
	refresh := make(chan struct{}, 1)
	mqttOptions := mqtt.NewClientOptions().AddBroker(fmt.Sprintf("mqtt://%s:%d", appConfig.MqttHost, appConfig.MqttPort)).SetClientID("ai-mqtt")
	mqttOptions.SetOrderMatters(false) // Allow out of order messages (use this option unless in order delivery is essential)
	mqttOptions.SetCleanSession(true)
	mqttOptions.SetResumeSubs(false)
	mqttOptions.Username = appConfig.MqttUser
	mqttOptions.Password = appConfig.MqttPassword
	mqttOptions.ConnectTimeout = time.Second // Minimal delays on connect
	mqttOptions.WriteTimeout = time.Second   // Minimal delays on writes
	mqttOptions.KeepAlive = 10               // Keepalive every 10 seconds so we quickly detect network outages
	mqttOptions.PingTimeout = time.Second    // local broker so response should be quick
	mqttOptions.ConnectRetry = true
	mqttOptions.AutoReconnect = true

	mqttOptions.OnConnectionLost = func(cl mqtt.Client, err error) {
		log.Warnf("connection lost: %v", err)
	}
	mqttOptions.OnConnect = func(mqtt.Client) {
		log.Print("connection established")
		select {
		case connected <- struct{}{}:
		default:
		}
	}
	mqttOptions.OnReconnecting = func(mqtt.Client, *mqtt.ClientOptions) {
		log.Print("attempting to reconnect")
	}

	mqttClient := mqtt.NewClient(mqttOptions)
	if token := mqttClient.Connect(); token.Wait() && token.Error() != nil {
		panic(token.Error())
	}
	log.Print("Connection is up")
	defer mqttClient.Disconnect(100)

	go restoreSubscriptions(mqttClient, log, connected, refresh, commandHandler(client, log, appConfig.DirectorHost, refresh))

	var result, err = AquaIllumination.GetAll(client, appConfig.DirectorHost)
	if err != nil {
		log.Errorf(err, "Unable to update")
	} else {
		queue.UpdateMQTT(*result, mqttClient, log, true)
		queue.UpdateHomeAssistant(*result, mqttClient, log, true)
	}

	go RunUpdateConfig(client, mqttClient, log, appConfig, &queue, refresh)
	RunUpdate(client, mqttClient, log, appConfig, &queue)
}

const logRate = time.Second * 1
const logAllRate = time.Minute * 1

func RunUpdateConfig(client http.Client, mqttClient mqtt.Client, log logger.ILog, config appSettings.Config, queue *aimqtt.AiMqtt, refresh <-chan struct{}) {
	c := make(chan os.Signal, 1) // we need to reserve to buffer size 1, so the notifier are not blocked
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	for {
		select {
		case <-c:
			queue.PublishMQTT(mqttClient, log, "status", "offline", true)
			log.Debug("Exit Application")
			return
		case <-refresh:
			refreshConfig(client, mqttClient, log, config, queue)
		case <-time.After(logAllRate):
			refreshConfig(client, mqttClient, log, config, queue)
		}
	}
}

func refreshConfig(client http.Client, mqttClient mqtt.Client, log logger.ILog, config appSettings.Config, queue *aimqtt.AiMqtt) {
	log.Debug("Updating Config")
	result, err := AquaIllumination.GetAll(client, config.DirectorHost)
	if err != nil {
		log.Errorf(err, "Unable to update")
	} else {
		queue.UpdateMQTT(*result, mqttClient, log, true)
		queue.UpdateHomeAssistant(*result, mqttClient, log, true)
	}
}
func RunUpdate(client http.Client, mqttClient mqtt.Client, log logger.ILog, config appSettings.Config, queue *aimqtt.AiMqtt) {
	c := make(chan os.Signal, 1) // we need to reserve to buffer size 1, so the notifier are not blocked
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	for {
		select {
		case <-c:
			log.Debug("Exit Application")
			return
		case <-time.After(logRate):
			log.Debug("Updating State")
			var result, err = AquaIllumination.GetAll(client, config.DirectorHost)
			if err != nil {
				log.Errorf(err, "Unable to update state")
			} else {
				queue.UpdateMQTT(*result, mqttClient, log, false)
			}
		}
	}
}

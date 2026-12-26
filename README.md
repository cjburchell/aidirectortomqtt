# aidirectortomqtt

`aidirectortomqtt` bridges an Aqua Illumination Director lighting controller to MQTT and Home Assistant.

The service polls the Director HTTP API, publishes device state to MQTT topics, publishes Home Assistant MQTT discovery configuration, and listens for MQTT commands that toggle manual mode or change LED channel intensity.

## What It Does

- Reads tanks, groups, devices, device statistics, group LED colors, and group mode from the Aqua Illumination Director API.
- Publishes state under `aimqtt/` MQTT topics.
- Publishes Home Assistant discovery payloads under `homeassistant/`.
- Handles Home Assistant/MQTT commands for:
  - manual mode
  - light channel on/off
  - light channel brightness/intensity
- Polls state every second and refreshes discovery/configuration every minute.
- Restores all command subscriptions and refreshes state and discovery after MQTT reconnects. Failed subscriptions are retried and retained control commands are ignored.
- Director HTTP requests have a 10-second timeout.

## Configuration

Configuration is loaded through `github.com/cjburchell/settings-go`. `ConfigFile` may be set to point at a settings file; otherwise environment/default values are used.

| Setting | Default | Description |
| --- | --- | --- |
| `MQTT_HOST` | `localhost` | MQTT broker host |
| `MQTT_PORT` | `1883` | MQTT broker port |
| `MQTT_USER` | empty | MQTT username |
| `MQTT_PASSWORD` | empty | MQTT password |
| `DIRECTOR_HOST` | empty | Aqua Illumination Director host/IP |
| `MinLogLevel` | `INFO` | Minimum log level |
| `ConfigFile` | empty | Optional settings file path |

## Build

```powershell
go build ./...
```

To build the container image:

```powershell
docker build .
```

## Run

Run locally with environment variables:

```powershell
$env:MQTT_HOST="localhost"
$env:MQTT_PORT="1883"
$env:DIRECTOR_HOST="192.168.3.104"
go run .
```

Or use Docker Compose as a starting point:

```powershell
docker compose up --build
```

Review `docker-compose.yml` before relying on it unchanged. In normal Docker Compose networking, `MQTT_HOST=localhost` inside the app container refers to that container, not the Mosquitto service.

## MQTT Topics

State topics are rooted at `aimqtt/` and include controller, tank, group, device, and channel identifiers.

The app subscribes to these command topic patterns:

```text
aimqtt/+/tank/+/group/+/device/+/manualModeCommand
aimqtt/+/tank/+/group/+/device/+/+/toggle
aimqtt/+/tank/+/group/+/device/+/+/setintensity
```

Home Assistant discovery topics are published under:

```text
homeassistant/{platform}/{device}/{entity}/config
```

## Hydra discovery upgrade

1. Save the currently deployed bridge image tag or binary for rollback. Build the updated image with `docker build -t aidirectortomqtt:hydra-discovery .` or build a standalone binary with `go build -o <output-path> .`, replacing `<output-path>` with the path for the new binary.
2. Replace and restart only the bridge using its existing settings. For a Compose deployment that builds the bridge from this checkout, use `docker compose up -d --build --no-deps ai-mqtt` with the deployment's existing Compose configuration.
3. Keep Home Assistant connected to MQTT. On startup and about once per minute after a successful Director read, the bridge republishes discovery on the existing topics with the same unique IDs. Home Assistant updates the existing entities in place. This upgrade requires no entity removal or retained-message cleanup.

### Verify in Home Assistant

- Confirm that the 21 existing light entities across the three fixtures are available under their existing entity IDs and devices, with no duplicates.
- Inspect the light state attributes and confirm that `supported_color_modes` lists only `brightness`. Check that the controls show brightness and on/off, and observe state and brightness during a normal lighting schedule change.
- Check new log entries after a discovery refresh for Hydra RGB color mode errors. If a channel still shows stale capabilities, listen for its existing discovery topic and allow a refresh. Confirm that the payload contains numeric `"brightness_scale": 100` and omits both RGB topic keys. The bridge still publishes fixed-color telemetry on `/color`.

### Rollback

Restore the previous bridge image or binary with the same runtime settings and restart the bridge. It will republish the previous discovery payloads on the same topics. The previous payloads can bring back the RGB color mode errors.

## Project Layout

```text
main.go              Application wiring, MQTT subscriptions, polling loops
AquaIllumination/    Director API models, reads, and commands
aimqtt/              MQTT state publishing and Home Assistant discovery
settings/            Runtime configuration mapping
.ai/                 AI development context and architecture notes
```

## Validation

```powershell
go test ./...
go vet ./...
go build ./...
```

The Hydra discovery tests capture the bridge's MQTT publishes in memory and cover all seven channels for both fixture models.

## AI Development Context

AI-oriented repository context starts at [AI_CONTEXT.md](AI_CONTEXT.md). Supporting memory and architecture notes live in [.ai/](.ai/).

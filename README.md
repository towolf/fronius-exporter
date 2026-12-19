# fronius-exporter

A Prometheus exporter written in Go for **Fronius Symo GEN24 Plus** hybrid inverters paired with a **BYD HVS/HVS+/HVM** battery stack, Fronius Smart Meter, and optional Fronius Ohmpilot.

It combines **Modbus TCP (SunSpec)** and the official **Fronius Solar API v1** concurrently on each scrape so you get fast, complete electrical telemetry without missing battery BMS or site-level energy flow metrics—and without duplicate Prometheus time series.

![Fronius GEN24 & BYD HVS+ Grafana Dashboard](dashboards/screenshot.png)

## Why Both Modbus TCP and Solar API v1?

On a Fronius Symo GEN24 10 Plus + BYD HVS+, neither interface exposes everything on its own:

| Data Category | Modbus TCP (SunSpec) | Solar API v1 | Exporter Source |
|---|---|---|---|
| 3-phase inverter AC power, V (L-N & L-L), A, Hz, PF, VA, VAr | Models 111–113 (float) / 101–103 (int+SF) | Partial (`CommonInverterData` + `3PInverterData`) | **Modbus** (Solar API fallback) |
| Exact 64-bit lifetime AC Wh, insulation resistance (`Ris`), nameplate & control limits | Models 120, 122, 123 | Only `TOTAL_ENERGY` | **Modbus** |
| **Per-MPPT string power & lifetime Wh** + **DC battery charge/discharge power & lifetime Wh** | **Model 160 (4 repeating modules)** | Only V/A for PV strings, no Wh | **Modbus** (Solar API fallback) |
| Storage control state (`ChaSt`, `MinRsvPct`, `WChaMax`, `InWRte`/`OutWRte`, `ChaGriSet`) | **Model 124** | Not exposed | **Modbus** |
| **BYD BMS cell temperature**, exact DC V/A, `Capacity_Maximum` vs `DesignedCapacity`, hardware serial/model | `InBatV` often unimplemented; no cell temp | **`GetStorageRealtimeData.cgi`** | **Solar API** |
| **Site energy balance** (`P_Load`, `P_Grid`, `P_Akku`, `P_PV`, autonomy, self-consumption, `BackupMode`, `BatteryStandby`) | Not exposed | **`GetPowerFlowRealtimeData.fcgi`** | **Solar API** |
| Fronius `DeviceStatus` (`StatusCode`, `ErrorCode`, `InverterState`) & `Battery_Mode` | SunSpec `St`/`StVnd` only | **`GetInverterRealtimeData.cgi`** | **Solar API** |
| Smart Meter 3-phase power, V, A, Hz, PF, import/export Wh, reactive/apparent energy | **Unit ID 200: Models 211–214 / 201–204** | `GetMeterRealtimeData.cgi` (+ `Meter_Location_Current`) | **Modbus** + Solar API location |
| Fronius Ohmpilot (auto-discovered via `GetActiveDeviceInfo.cgi`) | Not exposed | **`GetOhmPilotRealtimeData.cgi`** | **Solar API** |
| BYD SOH %, min/max cell temp, BMS dynamic limits, inverter fan duty cycle %, module temps, uptime, 1-Ws battery energy, simultaneous service events, device/firmware/network status, configured battery & MPPT peak limits, cloud MQTT status | Not exposed | Not in Solar API v1 | **Optional `--internal-api.enabled`** (`/components/readable`, `/api/status/*`, and authenticated `/api/config/{batteries,powerunit}`, `/api/commands/*`) |

## Quick Start

### Docker (linux/amd64 & linux/arm64 — Raspberry Pi 5 ready)

Multi-arch images are published to GitHub Container Registry on pushes to `main` and version tags:

```bash
docker run -d --name fronius-exporter --restart unless-stopped \
  -p 9184:9184 \
  -e FRONIUS_HOST=192.168.1.50 \
  -e FRONIUS_INTERNAL_API_ENABLED=true \
  ghcr.io/towolf/fronius-exporter:latest
```

### Build & Run from Source

```bash
make build        # native binary
make build-arm64  # static ARM64 binary for Raspberry Pi 5
./fronius-exporter --host 192.168.1.50
```

Passing `--host` automatically targets:
- Modbus TCP: `192.168.1.50:502` (Inverter Unit ID `1`, Smart Meter Unit ID `200`, SunSpec base `40000`)
- Solar API v1: `http://192.168.1.50`

Metrics are served at `http://localhost:9184/metrics`, PV surplus status at `http://localhost:9184/surplus`, and health at `http://localhost:9184/healthz`.

### Modes

```bash
# Hybrid (recommended default: Modbus TCP + Solar API v1)
./fronius-exporter --host 192.168.1.50

# Modbus TCP only (zero HTTP calls)
./fronius-exporter --host 192.168.1.50 --solar-api.enabled=false

# Solar API v1 only (automatically enables 3PInverterData & full meter fallback)
./fronius-exporter --host 192.168.1.50 --modbus.enabled=false

# Hybrid + opt-in GEN24 internal API (BYD SOH, min/max cell temp, fan speed, uptime)
# Note: newer GEN24 firmware may return HTTP 401 for internal endpoints; handled non-fatally.
./fronius-exporter --host 192.168.1.50 --internal-api.enabled=true
```

## Configuration Reference

Every flag can also be set via an environment variable (`FRONIUS_*`). CLI flags take precedence over environment variables.

| CLI Flag | Env Var | Default | Description |
|---|---|---|---|
| `--host` | `FRONIUS_HOST` | *(required unless explicit URLs set)* | Inverter IP/hostname; sets defaults for Modbus TCP & Solar API |
| `--listen-addr` | `FRONIUS_LISTEN_ADDR` | `:9184` | HTTP listen address |
| `--metrics-path` | `FRONIUS_METRICS_PATH` | `/metrics` | HTTP metrics path |
| `--log.level` | `FRONIUS_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `--log.format` | `FRONIUS_LOG_FORMAT` | `text` | `text` or `json` |
| `--scrape.timeout` | `FRONIUS_SCRAPE_TIMEOUT` | `10s` | Overall scrape timeout |
| `--modbus.enabled` | `FRONIUS_MODBUS_ENABLED` | `true` | Enable SunSpec Modbus TCP |
| `--modbus.addr` | `FRONIUS_MODBUS_ADDR` | `<host>:<port>` | Explicit Modbus TCP `host:port` |
| `--modbus.port` | `FRONIUS_MODBUS_PORT` | `502` | Modbus TCP port |
| `--modbus.timeout` | `FRONIUS_MODBUS_TIMEOUT` | `5s` | Per-request Modbus TCP timeout |
| `--modbus.base-address` | `FRONIUS_MODBUS_BASE_ADDRESS` | `40000` | 0-based SunSpec starting register (`40001` 1-based) |
| `--modbus.inverter-unit-id` | `FRONIUS_MODBUS_INVERTER_UNIT_ID` | `1` | Inverter Modbus unit ID |
| `--modbus.meter-unit-ids` | `FRONIUS_MODBUS_METER_UNIT_IDS` | `200` | Comma-separated Smart Meter unit IDs (empty disables meter polling) |
| `--solar-api.enabled` | `FRONIUS_SOLAR_API_ENABLED` | `true` | Enable official Solar API v1 |
| `--solar-api.url` | `FRONIUS_SOLAR_API_URL` | `http://<host>` | Explicit Solar API base URL |
| `--solar-api.timeout` | `FRONIUS_SOLAR_API_TIMEOUT` | `5s` | HTTP timeout for Solar API |
| `--solar-api.inverter-id` | `FRONIUS_SOLAR_API_INVERTER_ID` | `1` | Fallback DeviceId if `GetActiveDeviceInfo` fails |
| `--solar-api.headers` | `FRONIUS_SOLAR_API_HEADERS` | `""` | Optional `Key=Value,Key2=Value2` HTTP headers |
| `--internal-api.enabled` | `FRONIUS_INTERNAL_API_ENABLED` | `false` | Opt-in GEN24 `/components/readable` and `/api/status/events` collection |
| `--internal-api.auth-user` | `FRONIUS_AUTH_USER` | `customer` | GEN24 WebUI Digest auth username for authenticated config endpoints |
| `--internal-api.auth-password` | `FRONIUS_AUTH_PASSWORD` | `""` | GEN24 WebUI Digest auth password; when set with `--internal-api.enabled`, scrapes `/api/config/{batteries,powerunit}` and `/api/commands/*` |
| `--internal-api.config-cache-ttl` | `FRONIUS_INTERNAL_API_CONFIG_CACHE_TTL` | `30m` | Cache TTL for slow-changing GEN24 status/config/command endpoints |
| `--surplus.path` | `FRONIUS_SURPLUS_PATH` | `/surplus` | HTTP path for PV surplus JSON endpoint (empty disables endpoint) |
| `--surplus.on-watts` | `FRONIUS_SURPLUS_ON_WATTS` | `400` | Minimum PV surplus power (W) to activate surplus |
| `--surplus.off-watts` | `FRONIUS_SURPLUS_OFF_WATTS` | `-100` | Net PV surplus power (W) below which surplus deactivates |
| `--surplus.off-import-watts` | `FRONIUS_SURPLUS_OFF_IMPORT_WATTS` | `100` | Grid import power (W) above which surplus deactivates |
| `--surplus.on-soc` | `FRONIUS_SURPLUS_ON_SOC` | `90` | Min battery SoC (%) to treat battery-charging PV excess as surplus (`>100` = grid export only) |
| `--surplus.off-soc` | `FRONIUS_SURPLUS_OFF_SOC` | `80` | Battery SoC (%) below which surplus deactivates when not exporting to grid |
| `--surplus.min-on` | `FRONIUS_SURPLUS_MIN_ON` | `10m` | Minimum duration surplus stays ON once activated (compressor protection) |
| `--surplus.min-off` | `FRONIUS_SURPLUS_MIN_OFF` | `5m` | Minimum duration surplus stays OFF once deactivated |
| `--surplus.on-delay` | `FRONIUS_SURPLUS_ON_DELAY` | `3m` | Minimum continuous duration surplus conditions must hold before turning ON (filters Smart Meter / inverter regulation spikes & brief cloud gaps) |
| `--surplus.off-delay` | `FRONIUS_SURPLUS_OFF_DELAY` | `1m` | Minimum continuous duration deficit/import must hold before turning OFF (rides through brief load/meter blips) |
| `--surplus.max-age` | `FRONIUS_SURPLUS_MAX_AGE` | `60s` | Max age of cached scrape data before `/surplus` triggers a fallback scrape |

## Sign Conventions & Label Alignment

- **Smart Meter & Site Grid Power** (`fronius_meter_power_active_total_watts`, `fronius_site_power_grid_watts`): **positive = importing from grid**, **negative = exporting to grid**.
- **Site Battery Power** (`fronius_site_power_battery_watts`): **positive = discharging**, **negative = charging**.
- **Site Load Power** (`fronius_site_power_load_watts`): Fronius convention (**negative = house consuming power**). Use `-fronius_site_power_load_watts` in Grafana if you prefer positive load graphs.
- **Unified labels**:
  - Modbus Smart Meter unit ID `200` (GEN24) or `240` (legacy) is normalized to `meter="0"`, matching Solar API meter `"0"`.
  - Modbus Model 124 storage control metrics use `storage="0"`, matching Solar API BYD storage `"0"`.
  - SunSpec Model 160 DC channels carry `inverter`, `module` (`"1"`..`"4"`), and `name` (`IDStr`, e.g., `MPPT 1`, `MPPT 2`, `StCha 3`, `StDisCha 4`).
- **Dynamic SunSpec walking**: Register addresses are never hardcoded—the exporter walks the SunSpec model chain from `40000` (`SunS`) to `0xFFFF`, supports both **Float** (`111–113`, `211–214`) and **Int+SF** (`101–103`, `201–204`) modes automatically, chunks reads to stay safely under Modbus's 125-register limit, omits `NaN`/unimplemented sentinels, and re-discovers automatically if firmware shifts block offsets.

## Useful PromQL Queries

```promql
# BYD HVS+ battery usable capacity health ratio (works with official Solar API alone!)
fronius_storage_capacity_maximum_watthours / fronius_storage_capacity_designed_watthours

# Daily PV yield per MPPT string (kWh)
increase(fronius_mppt_energy_watthours_total{module=~"1|2"}[24h]) / 1000

# Battery round-trip efficiency over 30 days (using Model 160 StCha/StDisCha counters)
increase(fronius_mppt_energy_watthours_total{module="4"}[30d])
  / increase(fronius_mppt_energy_watthours_total{module="3"}[30d])

# Daily grid import & export (kWh)
increase(fronius_meter_energy_import_watthours_total{meter="0"}[24h]) / 1000
increase(fronius_meter_energy_export_watthours_total{meter="0"}[24h]) / 1000
```

## PV Surplus Endpoint (`/surplus`)

For smart plugs (such as an ESPHome-flashed **Nous A1T** driving a dehumidifier), the exporter serves a lightweight JSON endpoint at `GET /surplus` and exposes `fronius_surplus_available` and `fronius_surplus_power_watts` as Prometheus metrics.

- **Zero extra inverter load**: reuses the latest Prometheus scrape snapshot as long as it is younger than `--surplus.max-age` (default `60s`), falling back to a single serialized on-demand scrape if stale.
- **Sustained surplus & spike rejection**: activates only when the battery is not actively discharging (`<= 50 W`) and either `grid_export >= --surplus.on-watts` (with net PV surplus `>= --surplus.on-watts`) or `battery_soc >= --surplus.on-soc` with net PV excess (`-grid_power - battery_power`) `>= --surplus.on-watts` and no grid import—and those conditions persist continuously for at least `--surplus.on-delay` (default `3m`). Deactivation similarly requires `--surplus.off-delay` (default `1m`) of sustained deficit/import after `--surplus.min-on`, alongside `--surplus.min-off` compressor hold timers.
- **Fail-safe**: immediately turns OFF (bypassing `min-on` and `off-delay`) if the inverter enters off-grid emergency `backup_mode`, and returns HTTP `503` with `"surplus": false, "stale": true` if inverter telemetry is unavailable or stale.

### Surplus State Machine & Settings

```mermaid
flowchart TD
    IN["<b>Telemetry Snapshot</b><br/>surplus_watts = -grid_power - battery_power<br/>Reuses cache if age ≤ <b>--surplus.max-age</b> (60s)<br/>else triggers a single on-demand scrape"]

    SAFE{"<b>Fail-Safe?</b>"}

    FAIL(["<b>Immediate OFF (Fail-Safe)</b><br/>Bypasses min-on &amp; off-delay<br/>stale_data (HTTP 503) / backup_mode"])

    STATE{"<b>Current<br/>State?</b>"}

    IN --> SAFE
    SAFE -->|"age &gt; max-age or backup_mode"| FAIL
    SAFE -->|"Fresh &amp; grid-tied"| STATE

    subgraph TURN_ON ["When Currently OFF  (OFF → ON)"]
        direction TB
        ON_COND["<b>Turn-ON Conditions</b><br/>Battery not discharging (≤ 50 W) AND either:<br/>• Grid export ≥ <b>--surplus.on-watts</b> (400 W)<br/>  &amp; surplus ≥ <b>--surplus.on-watts</b> (400 W)<br/>• SoC ≥ <b>--surplus.on-soc</b> (90%, &gt;100 disables)<br/>  &amp; surplus ≥ <b>--surplus.on-watts</b> (400 W)<br/>  &amp; grid import ≤ 50 W"]
        ON_TIMERS["<b>OFF → ON Timers</b><br/>• <b>--surplus.min-off</b> (5m) since last OFF<br/>• Conditions held ≥ <b>--surplus.on-delay</b> (3m)"]
        STAY_OFF(["<b>Stay OFF</b><br/>insufficient_surplus<br/>min_off_hold / on_delay"])
        GO_ON(["<b>Switch ON</b>  (surplus = true)<br/>grid_export / pv_surplus_high_soc<br/>Starts min-on timer"])

        ON_COND -->|"No (resets on-delay)"| STAY_OFF
        ON_COND -->|"Yes"| ON_TIMERS
        ON_TIMERS -->|"Waiting"| STAY_OFF
        ON_TIMERS -->|"Both elapsed"| GO_ON
    end

    subgraph TURN_OFF ["When Currently ON  (ON → OFF)"]
        direction TB
        OFF_COND["<b>Turn-OFF Conditions</b> (any triggers)<br/>• Grid import &gt; <b>--surplus.off-import-watts</b> (100 W)<br/>• Net surplus &lt; <b>--surplus.off-watts</b> (-100 W)<br/>• SoC &lt; <b>--surplus.off-soc</b> (80%) &amp; not exporting"]
        OFF_TIMERS["<b>ON → OFF Timers</b><br/>• <b>--surplus.min-on</b> (10m) since last ON<br/>• Condition held ≥ <b>--surplus.off-delay</b> (1m)"]
        STAY_ON(["<b>Stay ON</b><br/>active source / hysteresis_hold<br/>min_on_hold / off_delay"])
        GO_OFF(["<b>Switch OFF</b>  (surplus = false)<br/>grid_import / deficit / low_battery_soc<br/>Starts min-off timer"])

        OFF_COND -->|"No (resets off-delay)"| STAY_ON
        OFF_COND -->|"Yes"| OFF_TIMERS
        OFF_TIMERS -->|"Waiting"| STAY_ON
        OFF_TIMERS -->|"Both elapsed"| GO_OFF
    end

    STATE -->|"OFF"| ON_COND
    STATE -->|"ON"| OFF_COND

    classDef inputBox fill:#1e3a5f,stroke:#60a5fa,stroke-width:2px,color:#eff6ff
    classDef failSafe fill:#991b1b,stroke:#f87171,stroke-width:2px,color:#fef2f2
    classDef onState fill:#15803d,stroke:#4ade80,stroke-width:2px,color:#f0fdf4
    classDef stayOn fill:#14532d,stroke:#4ade80,stroke-width:1.5px,color:#dcfce7
    classDef offState fill:#334155,stroke:#94a3b8,stroke-width:2px,color:#f8fafc
    classDef stayOff fill:#1e293b,stroke:#94a3b8,stroke-width:1.5px,color:#e2e8f0

    class IN inputBox
    class FAIL failSafe
    class GO_ON onState
    class STAY_ON stayOn
    class GO_OFF offState
    class STAY_OFF stayOff

    style TURN_ON fill:none,stroke:#22c55e,stroke-width:2px,stroke-dasharray:5 5
    style TURN_OFF fill:none,stroke:#f59e0b,stroke-width:2px,stroke-dasharray:5 5
```

### Example Timer Timeline (Spikes, Clouds & Hold Timers)

```mermaid
gantt
    title Example Timer Timeline (Defaults — on-delay 3m / min-on 10m / off-delay 1m / min-off 5m)
    dateFormat HH:mm:ss
    axisFormat %Mm
    todayMarker off

    section PV & Grid Events
    Brief spike ≥ 400 W (1m — ignored)           :done, e1, 00:00:00, 00:01:00
    Sustained surplus ≥ 400 W                    :e2, 00:02:00, 00:08:00
    Cloud dip / deficit (2m during min-on)       :crit, e3, 00:08:00, 00:10:00
    Surplus resumes                              :e4, 00:10:00, 00:16:00
    Brief load blip (30s import over 100 W)      :crit, e5, 00:16:00, 00:16:30
    Sustained deficit (import over 100 W)        :crit, e6, 00:18:00, 00:20:00
    Sun returns ≥ 400 W (during min-off)         :e7, 00:20:00, 00:26:00

    section Active Timers
    on-delay resets (under 3m)                   :done, t1, 00:00:00, 00:01:00
    on-delay (3m) — satisfied                    :active, t2, 00:02:00, 00:05:00
    min-on hold (10m) — overrides cloud dip      :active, t3, 00:05:00, 00:15:00
    off-delay resets (under 1m)                  :done, t4, 00:16:00, 00:16:30
    off-delay (1m) — satisfied                   :crit, t5, 00:18:00, 00:19:00
    min-off hold (5m) — blocks early restart     :done, t6, 00:19:00, 00:24:00
    on-delay (3m) — overlaps min-off             :active, t7, 00:20:00, 00:23:00

    section Surplus Output
    OFF (insufficient_surplus / on_delay)        :done, s1, 00:00:00, 00:05:00
    ON (rides through cloud dip & 30s blip)      :active, s2, 00:05:00, 00:19:00
    OFF (min_off_hold until 24m)                 :done, s3, 00:19:00, 00:24:00
    ON (min-off & on-delay both elapsed)         :active, s4, 00:24:00, 00:26:00
```

Example response (`HTTP 200 OK`):

```json
{
  "surplus": true,
  "state": "ON",
  "reason": "grid_export",
  "surplus_watts": 3148.5,
  "grid_power_watts": -1250.5,
  "grid_export_watts": 1250.5,
  "pv_power_watts": 6307,
  "load_power_watts": 1137,
  "battery_power_watts": -1898,
  "battery_soc_percent": 68.4,
  "backup_mode": false,
  "stale": false,
  "age_seconds": 4.2,
  "hold_remaining_seconds": 540,
  "delay_remaining_seconds": 0,
  "updated_at": "2026-12-16T20:38:37Z"
}
```

### Example ESPHome Snippet (Nous A1T / ESP8266)

```yaml
http_request:
  verify_ssl: false
  timeout: 5s

binary_sensor:
  - platform: template
    id: pv_surplus
    name: "PV Surplus Available"
    on_press:
      - switch.turn_on: relay
    on_release:
      - switch.turn_off: relay

interval:
  - interval: 30s
    then:
      - http_request.get:
          url: http://<exporter-host>:9184/surplus
          capture_response: true
          max_response_buffer_size: 1024
          on_response:
            then:
              - lambda: |-
                  if (response->status_code != 200) {
                    id(pv_surplus).publish_state(false);
                    return;
                  }
                  json::parse_json(body, [](JsonObject root) -> bool {
                    id(pv_surplus).publish_state(root["surplus"] | false);
                    return true;
                  });
          on_error:
            then:
              - lambda: 'id(pv_surplus).publish_state(false);'
```

## Deployment & Grafana Dashboard

Example systemd unit and Prometheus scrape config are in [`deploy/fronius-exporter.service`](deploy/fronius-exporter.service) and [`deploy/prometheus.yml`](deploy/prometheus.yml). A minimal distroless multi-stage [`Dockerfile`](Dockerfile) and ready-to-import Grafana dashboard [`dashboards/fronius-gen24.json`](dashboards/fronius-gen24.json) are also included.

## Note

This exporter was built with Gemini and verified against a live Fronius Symo GEN24 10.0 Plus SC (firmware `1.42.10-1`) and BYD HVS+ stack.

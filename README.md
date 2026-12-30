# Intelligent Inbox

A Go service that receives JSON records from several source systems, stores them in PostgreSQL and asks a local language model whether each one is meaningful (`CLEAN`) or junk (`NOISE`). It targets records that pass schema checks but make no sense, such as a temperature of -9999 or a vendor called "asdfghj123".

People can correct the model. The latest corrections for a source system are added to the prompt for its next records.

The model runs on your own machine through [Ollama](https://ollama.com), so there is no API key and no cost per request.

## How it works

1. `POST /api/v1/ingest/:systemId` checks the required fields and stores the record as `PENDING`.
2. A background worker looks for waiting records every 10 seconds, oldest first.
3. For each record it builds a prompt from the record and up to 5 recent human corrections for the same system, and asks the model for a score, a status and a reason.
4. The verdict is saved on the record. `POST /api/v1/feedback` stores a correction for later prompts.

| Status | Meaning |
|---|---|
| `PENDING` | Not judged yet |
| `PENDING_RETRY` | The last attempt failed; tried again after at least a minute |
| `CLEAN`, `NOISE` | The model's verdict |
| `FAILED` | Given up after 3 failed attempts |

If Ollama is not running, is overloaded or does not have the model, the worker stops the current batch and tries again later. This does not count as an attempt, so an outage never turns records into `FAILED`. An unusable answer or a timeout (5 minutes) does count.

## Run it

You need Go 1.26 or newer, Docker and Ollama.

```
docker compose up -d
ollama pull llama3.2
```

Then start the server. In PowerShell:

```powershell
$env:POSTGRES_DSN = "postgres://inbox:inbox_secret@127.0.0.1:5433/intelligent_inbox?sslmode=disable"
go run ./cmd/server
```

In Bash:

```bash
cp .env.example .env
set -a; . ./.env; set +a
go run ./cmd/server
```

The tables are created at startup. The password in `docker-compose.yaml` is for local use only, and the database is reachable only from your own machine, on port 5433 so that it does not clash with an installed PostgreSQL.

| Variable | Default | |
|---|---|---|
| `POSTGRES_DSN` | required | PostgreSQL connection string |
| `OLLAMA_URL` | `http://127.0.0.1:11434` | Ollama server |
| `OLLAMA_MODEL` | `llama3.2` | Any chat model you have pulled |
| `PORT` | `8080` | HTTP port |

## API

```bash
# Send a record
curl -X POST http://127.0.0.1:8080/api/v1/ingest/iot \
  -d '{"device_id":"SENSOR-042","sensor_type":"temperature","value":-9999,"timestamp":"2026-01-15T10:30:00Z"}'

# Read records; all four parameters are optional, limit is at most 200
curl "http://127.0.0.1:8080/api/v1/records?system_id=iot&status=NOISE&limit=20&offset=0"
curl http://127.0.0.1:8080/api/v1/records/<id>

# Correct a verdict
curl -X POST http://127.0.0.1:8080/api/v1/feedback -H "Content-Type: application/json" \
  -d '{"record_id":"<id>","correct_label":"CLEAN","correction_note":"Calibration rig, sends -9999 on purpose"}'
```

`GET /health` answers as long as the process is up. It does not check the database or the model.

| System ID | Required fields |
|---|---|
| `procurement` | `invoice_id`, `vendor_name`, `total_amount`, `description` |
| `iot` | `device_id`, `sensor_type`, `value`, `timestamp` |
| `system3`, `system4` | `source_key`, `data` (any JSON except `null`) |

## Code layout

- `internal/domain`: records, errors, and the interfaces for storage and the model
- `internal/usecase`: ingestion, feedback and the worker; depends only on `domain`
- `internal/infrastructure`: the prompt and the Ollama client
- `internal/repository`: PostgreSQL storage with GORM
- `internal/api`: HTTP handlers with Echo
- `cmd/server`: wiring and shutdown

The domain structs carry GORM tags, so the domain package is not completely free of storage details. To use another model provider, implement `domain.AIJudge` and create it in `cmd/server/main.go`.

## Tests

```
go test ./...
```

The tests need no model. The storage tests are skipped unless `TEST_POSTGRES_DSN` points to a PostgreSQL database; they create the tables there and roll back their data. CI runs them against PostgreSQL 16.

## Limits

- How well records are classified depends on the model. The project has been tested by hand with a real model through Ollama, but the automated tests use a stand-in and do not measure accuracy.
- There is no authentication. Do not expose the service to a network you do not trust.
- A record can contain text that tries to influence the model. The prompt tells the model to ignore it, which is not a guarantee.
- A correction guides later prompts. It does not change the verdict on the corrected record.
- Run one instance only. Two workers would judge the same records twice.
- Requests are limited to 8 KB, and corrections that would make the prompt too long are left out.
- `FAILED` records are not retried, and there is no endpoint to reset them.

## Licence

[MIT](LICENSE)

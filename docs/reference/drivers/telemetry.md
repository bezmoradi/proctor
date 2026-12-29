# Telemetry

`proctor-sim otel` is a local OpenTelemetry receiver, and the `otel` driver reads what it received: `otel.spans` for traces and `otel.logs` for log records. Declare `otel: { official: otel }` under `drivers`, and point both the application's OTLP exporter and the driver's binding `endpoint` at the receiver, such as `http://127.0.0.1:4318`.

`trace: true` on an `http.request` sends a fresh sampled `traceparent` (`00-<random trace id>-<random span id>-01`) and puts its `trace_id` in the fact. Save it and read that trace:

```yaml
- id: call
  do: http.request
  identity: alice
  with: { method: GET, path: /api/v1/orders, query: { customer: "c-${run.id}" }, trace: true }
  expect: { equal: { $.status: 200, $.body.count: 1 } }
  save: { trace: $.trace_id }
- id: one-trace
  do: otel.spans
  with: { trace_id: "${trace}" }
  expect:
    length: { $.traces: 1 }
    unordered: { "$.traces[0].services": [orders-api, orders-worker] }
    equal: { "$.traces[0].root_count": 1 }
  eventually: { within: 10s, every: 250ms }
- id: error-status
  do: otel.spans
  with: { trace_id: "${trace}", kind: server }
  expect:
    any: { $.spans: { status.code: error, "attributes['http.response.status_code']": 500 } }
  eventually: { within: 10s, every: 250ms }
```

- The sampled flag makes a parent-based sampler (the SDK default, `parentbased_always_on`, or `ParentBased(TraceIDRatioBased(…))`) keep the trace whatever its ratio. Validation refuses `trace: true` together with a `traceparent` in `headers`, and `$.trace_id` in `save` or `expect` without `trace: true` (exit 3). Without `trace: true` the request is sent as before.
- Every `otel.*` step must set `trace_id`, or filter on a value that holds `${run.id}` or a saved value (exit 3, OTEL-01): the receiver keeps every scenario's and every run's telemetry, so an unscoped read would match other people's records. `${run.id}` can't be a trace id (it isn't 32 hex characters), so without `trace: true` save a `trace_id` the application returns, or filter on an attribute that holds `${run.id}`.
- Both reads are verification steps, refused in setup (FIX-03), and count as an act's state check only through a `relations` entry (targets `spans` and `logs`). TIME-14 applies to both (see [Streams](apis.md#streams)).
- Exporters send in batches, so read with `eventually`. In the test environment set `OTEL_BSP_SCHEDULE_DELAY=200` and `OTEL_BLRP_SCHEDULE_DELAY=200` (the SDK defaults wait up to 5 s for spans and 1 s for logs), `OTEL_TRACES_SAMPLER=parentbased_always_on`, and `OTEL_EXPORTER_OTLP_ENDPOINT=http://<receiver>:4318` with `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf` or `http/json`. A `none` read straight after the act passes before anything arrived, so assert what must be there first.
- The receiver speaks OTLP/HTTP only. An exporter that uses gRPC sends through a test-only collector ([Exporters that speak gRPC](#exporters-that-speak-grpc)).
- The receiver never resets: start it in the environment's `up` script, and restart it to empty it. Once it refuses anything (a request it can't read, one too large or of another media type, or records past its limits), every later `otel.*` fact has `overflow: true` and an `overflow_reason`, and so does a read matching more than 1,000 records. Then every claim on `$.spans`, `$.logs` or `$.count` but `any` and `present` fails, since a refused record could be the one `none` rules out.
- `excludes` on a list forbids attribute names: `excludes: { $.attribute_keys: [authorization, cookie, password] }`.

After every sample of `otel.spans` or `otel.logs`, Proctor looks in the text of `$.spans` or `$.logs`, keys and what a base64 text decodes to included (feature `telemetry.decoded_scan`), for every credential and secret it knows, of 4 characters or more: each bound identity's token or variant, each declared secret the binding sets, each binding `drivers.<name>.<key>_env` value, used by a step or not, and each value a `secret: true` save captured in an earlier step, whether or not that step passed. A hit FAILs the step at once with reason `secret_in_telemetry`, without sampling again under `eventually`, `consistently` or `never`; the report names the path, such as `$.spans[0].attributes['url.query']`, and whose value it holds, and shows the value only as `[redacted]`. Each record, known by its `seq`, is searched in the first scenario or table case that reads it, and in none after it: a later scenario whose read still returns the record, such as a read without `after`, isn't failed for what an earlier one sent, but a record no scenario read before is searched in the first one that does. A record that grows, such as an open WebSocket session, has what arrived since searched in the scenario that reads it.

## Operations and the receiver

- `otel.spans` (`trace_id`, `service`, `name`, `kind` `unspecified|internal|server|client|producer|consumer`, `status` `unset|ok|error`, `attributes` matched equal with their JSON type, `attribute_contains` text in a text attribute; fact `count`, `spans`, `traces` with `trace_id`, `span_count`, `services`, `root_count` and `error_count` over every received span of the trace, `services`, `attribute_keys`, `overflow`, `overflow_reason`) and `otel.logs` (`trace_id`, `service`, `severity_at_least` `TRACE` to `FATAL`, `body_contains`, `attributes`, `attribute_contains`; fact `count`, `logs`, `services`, `attribute_keys`, `overflow`, `overflow_reason`) read `POST <endpoint>/__proctor/spans` and `/__proctor/logs`. A span has `seq`, `received_at`, `service` (`unknown_service` without `service.name`), `scope`, `scope_version`, `scope_attributes`, `scope_schema_url`, `resource`, `resource_schema_url`, `attributes`, `trace_id`, `span_id`, `parent_span_id` (lower-case hex, `""` for none), `trace_state` (also on each of `links`), `name`, `kind`, `status.code` and `status.message`, `start_time`, `end_time`, `duration_ms`, `events`, `links` and `dropped`; a log record the same `seq`, `received_at`, `service`, `scope`, `scope_version`, `scope_attributes`, `scope_schema_url`, `resource`, `resource_schema_url` and `attributes`, and `time`, `observed_time`, `severity_number`, `severity` (from the number, else the text in upper case), `severity_text`, `body` (text, or the JSON value), `trace_id`, `span_id` (each `""` when the record has none or an invalid one, as OTLP asks), `event_name` and `dropped.attributes`, how many attributes the SDK cut (feature `otel.record_details`). `resource_schema_url` and `scope_schema_url` are the `schemaUrl` the application sent with the record's resource and its instrumentation scope, `""` when it sent none, so a specification can claim every signal names one semantic-conventions schema, such as `equal: { "$.spans[0].scope_schema_url": https://opentelemetry.io/schemas/1.45.0 }` (feature `otel.schema_url`); `scope` is the scope's name. Attributes are flattened (`parent.child` for nested maps, integers past ±2^53 as decimal text, bytes as base64, and a key sent twice as the list of its values); write a dotted key in brackets, `"$.spans[0].attributes['http.route']"`. `attribute_keys` lists the keys over the matched records, resource, scope, event and link attributes included, with the name of each map (`password` beside `password.value`) and of each map key inside a list (feature `otel.attribute_names`). An empty `body_contains` or `attribute_contains` text, such as an empty saved value, is ERROR `invalid_request`, since every text contains it. `severity_at_least` can't place a record whose only severity is a text other than those six, such as `CRITICAL`, so leaving one out sets `overflow` (feature `otel.unranked_severity`). Ready when `GET /__proctor/stats` answers as `proctor-sim otel`; a 404, or an answer from something else such as a collector, isn't retried, and an answer over 15 MiB is ERROR. Binding `endpoint`; no policy.
- `proctor-sim otel [--addr 127.0.0.1:4318]` answers OTLP/HTTP `POST /v1/traces`, `/v1/logs` and `/v1/metrics` (metrics are counted and discarded) in `application/x-protobuf` or `application/json`, gzip or not. Any other media type, OTLP/gRPC included, or another encoding is 415, data it can't read 400 with a `google.rpc.Status` (in OTLP/JSON, ids must be hex, not base64), and a request over 64 MiB after decompression 413. It keeps the oldest 100,000 spans, 100,000 log records and 256 MiB of records, and refuses newer ones with a partial success (`rejectedSpans` or `rejectedLogRecords`), which clients don't retry. `GET /__proctor/stats` shows the counts, the refusals since it started and each service's last export, and `GET /__proctor/routes` answers as `proctor-sim otel`, so a driver of the application pointed at the receiver fails `proof not_a_sim` ([Simulators standing in for the application](fakes.md#simulators-standing-in-for-the-application)).

## Exporters that speak gRPC

An application whose exporter speaks only OTLP/gRPC sends to a collector that passes what it gets on to the receiver over OTLP/HTTP. The collector's own image runs this configuration as it is:

```yaml
# proctor/environments/otel-collector.yaml
receivers:
  otlp:
    protocols:
      grpc: { endpoint: "0.0.0.0:4317" }
processors:
  batch: { timeout: 200ms }
exporters:
  otlphttp: { endpoint: "http://otel-sim:4318" }
service:
  pipelines:
    traces: { receivers: [otlp], processors: [batch], exporters: [otlphttp] }
    metrics: { receivers: [otlp], processors: [batch], exporters: [otlphttp] }
    logs: { receivers: [otlp], processors: [batch], exporters: [otlphttp] }
```

```yaml
# compose.yaml
services:
  otel-sim:
    image: gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
    command: [/opt/proctor/proctor-sim, otel, --addr, "0.0.0.0:4318"]
    volumes: ["${SIMS_DIR:?}/proctor-sim:/opt/proctor/proctor-sim:ro"]
    ports: ["127.0.0.1:4318:4318"]
  otel-collector:
    image: otel/opentelemetry-collector:0.140.0@sha256:6852803128c97a37fd2bafb989a04a10e3af920737d8eee998eefdfcebc698be
    command: [--config=/etc/otelcol/config.yaml]
    volumes: ["./proctor/environments/otel-collector.yaml:/etc/otelcol/config.yaml:ro"]
```

- Point the application's exporter at `http://otel-collector:4317` with `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`, and the otel driver's binding `endpoint` at `http://127.0.0.1:4318`. [Simulators in containers](fakes.md#simulators-in-containers) says where `proctor-sim otel` comes from; a receiver on the host works too, with the collector's exporter pointed at it.
- The batch processor adds up to its `timeout` (200 ms here) to the SDK's own delay, so allow for it in `within`. The `metrics` pipeline keeps an application that also exports metrics from getting an error; the receiver counts and discards them.
- The images are the ones this recipe was checked with; pin and update them like any image the environment uses.

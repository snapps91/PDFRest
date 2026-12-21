# pdfrest

[![Version](https://img.shields.io/badge/version-1.4.0-blue)](VERSION)
[![CI](https://img.shields.io/github/actions/workflow/status/snapps91/pdfrest/ci.yml?branch=main)](https://github.com/snapps91/pdfrest/actions/workflows/ci.yml)

**HTML in. PDF out.**

pdfrest is a small, production-ready internal service that turns HTML into PDF through a single REST call. It combines a minimal Go API with the rendering quality of headless Chromium.

- **Simple API** — send HTML to one endpoint and receive a PDF.
- **Ready to run** — the container includes the service, Chromium, fonts, and init handling.
- **Lean by design** — no third-party Go modules and no browser automation framework.
- **Efficient at runtime** — Chromium starts on demand, is reused across requests, and stops when idle.

> [!IMPORTANT]
> pdfrest is intended to be called by a trusted backend inside an application architecture. It does not provide authentication or tenant isolation and should not be exposed directly as a public API.

## Quick start

Start the official container:

```bash
docker run --name pdfrest --rm -p 127.0.0.1:8080:8080 snapps91/pdfrest:latest
```

Send some HTML and save the generated PDF:

```bash
curl --fail --silent --show-error \
  -H 'Content-Type: text/html; charset=utf-8' \
  --data-binary '<!doctype html><h1>Hello PDF</h1><p>Rendered by Chromium.</p>' \
  http://localhost:8080/api/v1/pdf \
  --output hello.pdf
```

That is the complete integration: an HTTP request containing HTML and an `application/pdf` response. On the first request, pdfrest starts Chromium automatically.

The official image is available on [Docker Hub](https://hub.docker.com/r/snapps91/pdfrest).

## Small API, capable runtime

The public interface stays deliberately small while pdfrest handles the browser lifecycle and rendering details internally:

```text
POST HTML -> acquire or start Chromium -> render through CDP -> return PDF -> release
```

Under the hood, pdfrest provides:

- lazy Chromium startup and automatic idle shutdown;
- browser leases that protect active and concurrent renders from shutdown;
- reusable CDP connections and a fresh browser context per document;
- streamed PDF transfer from Chromium;
- request timeouts, body-size limits, and graceful shutdown;
- side-effect-free health checks that do not wake an idle browser;
- support for either a locally managed or remote Chromium instance;
- a direct WebSocket/CDP client implemented in Go, without heavy external dependencies.

The result is a focused rendering component that is easy to deploy, predictable to operate, and straightforward to scale horizontally.

## REST API

### `POST /api/v1/pdf`

The request body is treated as HTML regardless of its content type. A successful response contains the generated PDF with:

```http
Content-Type: application/pdf
Content-Disposition: inline; filename="document.pdf"
```

An empty body returns `400 Bad Request`. A body larger than `MAX_BODY_BYTES` returns `413 Request Entity Too Large`.

#### Query parameters

All parameters are optional.

| Parameter | Value | Description |
| --- | --- | --- |
| `landscape` | boolean | Use landscape orientation |
| `display_header_footer` | boolean | Display the print header and footer; defaults to `false` |
| `header_template` | HTML | Header template; supports `date`, `title`, `url`, `pageNumber`, and `totalPages` class placeholders |
| `footer_template` | HTML | Footer template with the same placeholders as `header_template` |
| `scale` | number | Set the page rendering scale from `0.1` to `2` |
| `paper_format` | string | `Letter`, `Legal`, `Tabloid`, `Ledger`, or `A0`–`A6`; overrides custom dimensions |
| `paper_width` | length | Paper width; inches by default, or use `in`, `cm`, `mm`, or `px` |
| `paper_height` | length | Paper height; inches by default, or use `in`, `cm`, `mm`, or `px` |
| `margin_top` | length | Top margin; inches by default, or use `in`, `cm`, `mm`, or `px` |
| `margin_bottom` | length | Bottom margin; inches by default, or use `in`, `cm`, `mm`, or `px` |
| `margin_left` | length | Left margin; inches by default, or use `in`, `cm`, `mm`, or `px` |
| `margin_right` | length | Right margin; inches by default, or use `in`, `cm`, `mm`, or `px` |
| `print_background` | boolean | Print CSS backgrounds; defaults to `true` |
| `page_ranges` | string | Pages to print, for example `1-3,5` |
| `prefer_css_page_size` | boolean | Prefer the page size declared by CSS `@page` instead of scaling to the configured paper |
| `generate_tagged_pdf` | boolean | Generate a tagged, accessible PDF from the document accessibility tree |
| `generate_document_outline` | boolean | Generate PDF bookmarks from semantic document headings |
| `omit_background` | boolean | Make the default page background transparent |
| `wait_for_fonts` | boolean | Wait for `document.fonts.ready` before printing |

Example with custom page settings:

```bash
curl --fail --silent --show-error \
  -H 'Content-Type: text/html; charset=utf-8' \
  --data-binary @invoice.html \
  'http://localhost:8080/api/v1/pdf?paper_width=210mm&paper_height=297mm&margin_top=0.5&margin_bottom=0.5' \
  --output invoice.pdf
```

Generate an accessible A4 PDF with bookmarks and wait until webfonts are ready:

```bash
curl --fail --silent --show-error \
  -H 'Content-Type: text/html; charset=utf-8' \
  --data-binary @report.html \
  'http://localhost:8080/api/v1/pdf?paper_format=A4&generate_tagged_pdf=true&generate_document_outline=true&wait_for_fonts=true' \
  --output report.pdf
```

Header and footer templates are query-string values and therefore must be URL-encoded. Chrome injects values into elements carrying one of the supported classes. For example, a page counter can use `<span class="pageNumber"></span>/<span class="totalPages"></span>` inside `footer_template`; set `display_header_footer=true` to show it.

`generate_tagged_pdf` and `generate_document_outline` are experimental Chrome DevTools Protocol options. They are available in current Chrome/Chromium, including the browser shipped in the current container image. When using a remotely managed browser, use a recent Chrome version before enabling them. Omitting every new parameter preserves the existing rendering behavior.

### `GET /healthz`

Returns `200 OK` with the body `ok` when the service is healthy.

```bash
curl --fail http://localhost:8080/healthz
```

The check behaves according to the current browser state:

- when Chromium is stopped, it verifies the executable and endpoint configuration without starting it;
- when Chromium is running, it verifies the live CDP connection.

Health checks never start Chromium or reset its idle timeout.

## Configuration

Configuration is provided through environment variables.

| Variable | Default | Description |
| --- | --- | --- |
| `ADDR` | `:8080` | Address the HTTP server binds to |
| `CHROME_AUTO_START` | `true` | Start and stop a local Chromium process on demand |
| `CHROME_BIN` | auto-detected | Chromium or Chrome executable name or absolute path |
| `CHROME_ENDPOINT` | `http://127.0.0.1:9222` | Local debugging endpoint, or remote endpoint when automatic startup is disabled |
| `CHROME_WS` | empty | Explicit DevTools WebSocket URL; setting it disables managed startup |
| `CHROME_USER_DATA_DIR` | temporary per process | Optional persistent Chromium profile directory |
| `CHROME_IDLE_TIMEOUT` | `5m` | Stop Chromium after this much rendering inactivity; `0` keeps it running |
| `CHROME_STARTUP_TIMEOUT` | `10s` | Maximum time to wait for Chromium to start |
| `CHROME_SHUTDOWN_TIMEOUT` | `5s` | Grace period before Chromium is force-killed |
| `REQUEST_TIMEOUT` | `30s` | Per-request timeout, including a possible browser startup |
| `MAX_BODY_BYTES` | `5242880` | Maximum request body size in bytes (5 MiB) |
| `PDF_WAIT` | `0s` | Optional delay before printing, useful for asynchronously rendered content |
| `CDP_POOL_SIZE` | `4` | Maximum idle browser connections, 0 to 256 |
| `MAX_CONCURRENT_RENDERS` | `4` | Requests admitted at once, including body reads and response writes, 1 to 256 |
| `MAX_QUEUE_SIZE` | `20` | Waiting requests, 0 to 10000. Zero rejects immediately at capacity |
| `QUEUE_TIMEOUT` | `5s` | Maximum wait within the request timeout |
| `MAX_PDF_BYTES` | `33554432` | Maximum decoded PDF size, 1 byte to 512 MiB |
| `ALLOW_NETWORK` | `true` | Load external images, stylesheets and fonts. Set to `false` for offline rendering |
| `ALLOW_JAVASCRIPT` | `false` | Allow scripts in submitted pages |
| `CHROME_NO_SANDBOX` | `false` | Explicitly disable the managed browser sandbox. Unsafe for untrusted input |
| `ENABLE_METRICS` | `false` | Expose Prometheus metrics on `GET /metrics` for trusted monitoring clients |

For example, keep Chromium alive for 15 minutes after the latest render:

```bash
docker run --name pdfrest --rm -p 127.0.0.1:8080:8080 \
  -e CHROME_IDLE_TIMEOUT=15m \
  snapps91/pdfrest:latest
```

### Migration and operational limits

External resources load by default. Templates that fetch resources using JavaScript also require `ALLOW_JAVASCRIPT=true`. For offline rendering, set `ALLOW_NETWORK=false` and embed resources as data URLs. Keep the sandbox enabled and use a runtime that supports Chromium sandboxing. Verify startup by submitting a PDF request, since an idle health check only checks the executable and configuration. Chromium startup fails if sandboxing is unavailable. See [deployment safeguards](SECURITY.md#deployment-safeguards).

Invalid settings fail startup. Keep `PDF_WAIT` below `REQUEST_TIMEOUT`. Request bodies are capped at 128 MiB even when configured higher (higher settings fail startup). Discovery responses and WebSocket handshakes have a 64 KiB read budget. Incoming CDP frames and messages are limited to 8 and 16 MiB respectively. PDF chunks are requested in blocks of up to 256 KiB. The complete PDF is buffered before HTTP success so oversized documents can be rejected cleanly.

Responses include `X-Request-ID`. Body read timeouts return 408, oversized inputs 413, oversized PDFs 422, full or expired queues 503 with `Retry-After`, browser unavailability 503 and rendering timeouts 504. Metrics include active and queued requests, rejections, completions, failures and Go heap usage. Monitor Chromium memory separately at container level.

Run `TEST_CHROME=1 go test -race -cover ./...` with a local Chrome installation to exercise real rendering, network restrictions and isolation.

### Remote Chromium

Use a browser-level CDP endpoint with browser context support. Page WebSockets are rejected. To connect to an externally managed browser, disable automatic startup and configure either its HTTP debugging endpoint or WebSocket URL:

```bash
CHROME_AUTO_START=false \
CHROME_ENDPOINT=http://chrome:9222 \
./bin/pdfrest
```

## Run locally

Requirements:

- Go 1.25 or later;
- Chromium or Google Chrome.

Clone and start the service:

```bash
git clone https://github.com/snapps91/pdfrest.git
cd pdfrest
go run ./src
```

The browser executable is detected from common names and locations. Set `CHROME_BIN` when it is installed elsewhere:

```bash
CHROME_BIN=/path/to/chromium go run ./src
```

Chromium remains stopped until the first PDF request. To build or test the project instead:

```bash
make build
make test
```

## Measure PDF throughput

Start PDFRest and run `./scripts/benchmark.sh` with Go 1.25 or later. The default target is `http://127.0.0.1:8080/api/v1/pdf`. Use a representative template and the same PDF options as your application for capacity planning.

```bash
HTML_FILE=report.html ENDPOINT='/api/v1/pdf?paper_format=A4&wait_for_fonts=true' \
  LEVELS=1,2,4,8,12,16,20,24,28,32 DURATION_SECONDS=30 CONFIRM_SECONDS=60 \
  MAX_P95_MS=2000 MAX_ERROR_PCT=0 ./scripts/benchmark.sh
```

Each client sends another request after completing the previous one. The benchmark reuses HTTP connections, backs off for 100 ms on errors and discards response bodies after reading them. It checks HTTP 200, the PDF content type and the `%PDF-` signature.

- Each level starts with a warm-up (`WARMUP_SECONDS=2`). Throughput counts PDFs completed during the measurement window (`DURATION_SECONDS=10`). Latency and error checks also include outstanding requests that finish after the window.
- The first level with no completed PDFs, any errors or p95 above 2 seconds stops the default ramp. Adjust `MAX_ERROR_PCT` and `MAX_P95_MS` to match your service objectives. `CURL_TIMEOUT` defaults to 60 seconds per request.
- The fastest passing level is tested again for `CONFIRM_SECONDS=20`. If it fails, the next fastest passing level is tried. The reported capacity is the lower throughput of the two passing runs. Results apply to the tested levels, template, hardware and network. For production estimates, use a separate load generator.

Use `CONCURRENCY=4 ./scripts/benchmark.sh` to measure a single concurrency level. If both variables are set, `LEVELS` takes precedence over `CONCURRENCY`.

## License

[MIT](LICENSE)

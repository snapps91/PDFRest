# Changelog

All notable changes to this project will be documented in this file.

## 1.4.0

### Upgrade notes
- External images, stylesheets and fonts remain enabled by default. Set `ALLOW_NETWORK=false` for offline rendering.
- Page JavaScript is disabled by default. Set `ALLOW_JAVASCRIPT=true` for templates that rely on scripts.
- Managed Chromium now runs with its sandbox enabled. Verify that the container runtime supports sandboxing before upgrading.
- Remote Chromium requires a browser-level WebSocket with browser context support. Page-level WebSockets are rejected.
- Invalid configuration values now fail startup. Keep `PDF_WAIT` below `REQUEST_TIMEOUT`.

### PDF rendering
- Added HTML headers and footers, CSS page-size preference, tagged accessible PDFs and document outlines.
- Added standard paper formats (`Letter`, `Legal`, `Tabloid`, `Ledger`, and `A0` through `A6`).
- Added transparent PDF backgrounds and optional webfont readiness waits.
- Added `cm`, `mm`, `px`, and `in` units to every paper and margin length.
- Added early validation for Chrome scale limits, dimensions, margins, booleans, and page ranges.

### Security and reliability
- Required BusyBox, `busybox-binsh` and `ssl_client` version `1.38.0-r12` or later in the runtime image to address CVE-2026-124747.
- Isolated each document in a disposable browser context. `CDP_POOL_SIZE` now controls idle browser connections only.
- Limited concurrent requests to 4 by default, with up to 20 queued for up to 5 seconds. Overload returns HTTP 503 with `Retry-After`.
- Limited decoded PDFs to 32 MiB by default (`MAX_PDF_BYTES`). Oversized PDFs return HTTP 422.
- Bounded browser discovery responses, WebSocket handshakes, frames and reassembled messages.
- Improved cleanup of CDP streams and browser contexts after errors or cancellation. Extended graceful shutdown to accommodate in-flight requests.
- Removed sensitive browser configuration from startup logs and added `X-Request-ID` for log correlation.

### Operations and testing
- Updated the build and runtime images to Alpine Linux 3.25.
- Added optional Prometheus metrics at `GET /metrics` with `ENABLE_METRICS=true`.
- Added real-browser tests for isolation, resource loading and script controls, plus regression tests for cancellation and resource limits.
- Added race detection, `govulncheck` and Trivy image scanning to CI. Extended end-to-end tests to support Apple Container alongside Docker.

## 1.3.0
- Moved Chromium lifecycle management into the Go service.
- Added on-demand browser startup, request leases, idle shutdown, and automatic restart.
- Made health checks side-effect free so probes do not start or keep Chromium alive.
- Added configuration for the Chrome binary, profile, and lifecycle timeouts.
- Removed supervisord; `pdfrest` now owns Chromium directly and `tini` only handles init duties.
- Added concurrent lifecycle and race-safety tests.

## 1.2.0
- Reorganized project structure: moved all Go source files into a `src/` subdirectory.
- Kept all existing functionality intact; no behavioral changes.

## 1.1.4
- Implemented a session pooling system for Chrome DevTools Protocol (CDP) WebSocket connections.
- Added streamed PDF reading through the CDP `ReturnAsStream` transfer mode.
- Added the `CDP_POOL_SIZE` configuration option to control reusable CDP sessions.
- Improved rendering throughput by reusing CDP sessions across PDF requests.

## 1.1.3
- Removed external WebSocket dependencies by implementing a native RFC6455 client.
- Preserved the existing CDP request/response flow while switching transports.
- Added PDF_TIME to the /api/v1/pdf call log. This displays the conversion time Chromium takes to generate the PDF.

## 1.1.2
- Replaced chromedp with a minimal CDP websocket client for Chrome automation.
- Kept PDF rendering flow intact while switching to direct CDP calls.
- Updated Chrome health checks to use the new CDP client.

## 1.0.0
- Initial release of pdfrest

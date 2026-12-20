#!/usr/bin/env bash
set -euo pipefail

RUNTIME="${RUNTIME:-docker}"
IMAGE="${IMAGE:-pdfrest:integration-test}"
PORT="${PORT:-18080}"
CONTAINER_NAME="${CONTAINER_NAME:-pdfrest-integration-test-$$}"
BASE_URL="http://127.0.0.1:${PORT}"
TMP_DIR="$(mktemp -d)"

started=false
cleanup() {
  status=$?
  trap - EXIT

  if [ "$started" = true ] && [ "$status" -ne 0 ]; then
    "$RUNTIME" logs "$CONTAINER_NAME" >&2 || true
  fi

  if [ "$started" = true ]; then
    "$RUNTIME" rm --force "$CONTAINER_NAME" >/dev/null 2>&1 || true
  fi
  rm -rf "$TMP_DIR"
  exit "$status"
}
trap cleanup EXIT

"$RUNTIME" build --file Containerfile --tag "$IMAGE" .
set --
if [ "$RUNTIME" = docker ] && [ -n "${DOCKER_SECCOMP_PROFILE:-}" ]; then
  set -- --security-opt "seccomp=$DOCKER_SECCOMP_PROFILE"
fi
"$RUNTIME" run \
  "$@" \
  --detach \
  --name "$CONTAINER_NAME" \
  --env ENABLE_METRICS=true \
  --publish "127.0.0.1:${PORT}:8080" \
  "$IMAGE" >/dev/null

started=true
healthy=false
for _ in $(seq 1 60); do
  if curl --fail --silent "$BASE_URL/healthz" --output "$TMP_DIR/health.txt"; then
    healthy=true
    break
  fi

  if [ "$RUNTIME" = docker ] && [ "$(docker inspect --format '{{.State.Running}}' "$CONTAINER_NAME")" != "true" ]; then
    break
  fi

  sleep 1
done

if [ "$healthy" != "true" ] || [ "$(<"$TMP_DIR/health.txt")" != "ok" ]; then
  echo "Application did not become healthy" >&2
  exit 1
fi

# The idle health check only checks for an executable. Exercise the sandbox
# as the image user and keep Chromium's stderr visible if startup fails.
if [ "$RUNTIME" = docker ]; then
  if ! docker exec "$CONTAINER_NAME" sh -ec '
    profile=$(mktemp -d)
    trap '\''rm -rf "$profile"'\'' EXIT
    timeout 30 "$CHROME_BIN" --headless --disable-gpu --disable-dev-shm-usage \
      --no-first-run --user-data-dir="$profile" --dump-dom about:blank
  ' >"$TMP_DIR/browser.html" 2>"$TMP_DIR/browser.log" || ! grep -qi '<html' "$TMP_DIR/browser.html"; then
    echo "Chromium failed to render about:blank inside Docker" >&2
    cat "$TMP_DIR/browser.log" >&2
    exit 1
  fi
fi

status_code="$(curl \
  --silent \
  --output "$TMP_DIR/method-not-allowed.txt" \
  --write-out '%{http_code}' \
  "$BASE_URL/api/v1/pdf")"
if [ "$status_code" != "405" ]; then
  echo "Expected GET /api/v1/pdf to return 405, got $status_code" >&2
  exit 1
fi

status_code="$(curl \
  --silent \
  --request POST \
  --output "$TMP_DIR/empty-body.txt" \
  --write-out '%{http_code}' \
  "$BASE_URL/api/v1/pdf")"
if [ "$status_code" != "400" ]; then
  echo "Expected an empty PDF request to return 400, got $status_code" >&2
  exit 1
fi

HTML_PAYLOAD='<!doctype html><html><head><meta charset="utf-8"><title>Integration test</title></head><body><h1>pdfrest</h1><p>End-to-end test</p></body></html>'

curl \
  --fail \
  --silent \
  --show-error \
  --dump-header "$TMP_DIR/headers.txt" \
  --header 'Content-Type: text/html; charset=utf-8' \
  --data-binary "$HTML_PAYLOAD" \
  "$BASE_URL/api/v1/pdf?paper_format=A4&margin_top=1cm&print_background=true&display_header_footer=true&header_template=%3Cspan%20class%3Dtitle%3E%3C%2Fspan%3E&footer_template=%3Cspan%20class%3DpageNumber%3E%3C%2Fspan%3E%2F%3Cspan%20class%3DtotalPages%3E%3C%2Fspan%3E&prefer_css_page_size=false&generate_tagged_pdf=true&generate_document_outline=true&omit_background=true&wait_for_fonts=true" \
  --output "$TMP_DIR/document.pdf"

if ! grep -Eiq '^content-type:[[:space:]]*application/pdf[[:space:]]*$' "$TMP_DIR/headers.txt"; then
  echo "PDF response has an unexpected Content-Type" >&2
  sed -n '1,20p' "$TMP_DIR/headers.txt" >&2
  exit 1
fi

if ! grep -Eiq '^content-disposition:[[:space:]]*inline;[[:space:]]*filename="document\.pdf"[[:space:]]*$' "$TMP_DIR/headers.txt"; then
  echo "PDF response has an unexpected Content-Disposition" >&2
  sed -n '1,20p' "$TMP_DIR/headers.txt" >&2
  exit 1
fi

if [ "$(LC_ALL=C head -c 5 "$TMP_DIR/document.pdf")" != "%PDF-" ]; then
  echo "Response body is not a PDF document" >&2
  exit 1
fi

pdf_size="$(wc -c <"$TMP_DIR/document.pdf")"
if [ "$pdf_size" -lt 1000 ]; then
  echo "Generated PDF is unexpectedly small: $pdf_size bytes" >&2
  exit 1
fi

if ! LC_ALL=C grep -a -q '/StructTreeRoot' "$TMP_DIR/document.pdf"; then
  echo "Generated PDF is missing the tagged accessibility structure" >&2
  exit 1
fi

if ! LC_ALL=C grep -a -q '/Outlines' "$TMP_DIR/document.pdf"; then
  echo "Generated PDF is missing the document outline" >&2
  exit 1
fi

grep -Eiq '^x-request-id:[[:space:]]*[0-9a-f]{32}[[:space:]]*$' "$TMP_DIR/headers.txt"
curl --fail --silent "$BASE_URL/metrics" --output "$TMP_DIR/metrics.txt"
grep -Eq '^pdfrest_completed_total 1$' "$TMP_DIR/metrics.txt"

echo "End-to-end test passed; generated PDF size: $pdf_size bytes"

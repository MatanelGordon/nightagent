#!/bin/sh
# Runs the browser test on free ports, so it never meets another agent's run.
set -eu
free() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
NIGHTAGENT_E2E_PORT=$(free)
NIGHTAGENT_E2E_VLLM_PORT=$(free)
NIGHTAGENT_SCREENSHOTS=${NIGHTAGENT_SCREENSHOTS:-$(mktemp -d)}
export NIGHTAGENT_E2E_PORT NIGHTAGENT_E2E_VLLM_PORT NIGHTAGENT_SCREENSHOTS
make e2e GO="${GO:-go}"

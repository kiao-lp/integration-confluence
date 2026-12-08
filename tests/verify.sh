#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
    printf '%s\n' 'Usage: tests/verify.sh REPERTOIRE_WORKER_M3' >&2
    exit 2
fi
package=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
worker=$(CDPATH= cd -- "$1" && pwd)
overlay=$(mktemp)
trap 'rm -f -- "$overlay"' EXIT
python3 - "$worker" "$package" "$overlay" <<'PY'
import json
import os
import sys
from pathlib import Path

worker, package, overlay = map(Path, sys.argv[1:])
target = worker / 'internal/core/httpbroker/lot_a_recette_test.go'
test = package / 'tests/m3_test.go'
replace = {str(target): str(test)}
if os.environ.get('KIAO_TEST_BROKER_IMAGE'):
    target = worker / 'internal/hybridflow-runner/http/lot_a_callers_test.go'
    replace[str(target)] = str(package / 'tests/callers_test.go')
overlay.write_text(json.dumps({'Replace': replace}))
PY
cd "$worker"
KIAO_A_PACKAGE="$package" go test -overlay="$overlay" -race -count=1 -v \
    ./internal/core/httpbroker -run '^TestLotARecipe$'

if [ -n "${KIAO_TEST_BROKER_IMAGE:-}" ]; then
    KIAO_A_PACKAGE="$package" KIAO_TEST_CONTAINER_EXEC=1 \
        go test -overlay="$overlay" -race -count=1 -v \
        ./internal/hybridflow-runner/http -run '^TestLotAIsolatedCallers$'
fi

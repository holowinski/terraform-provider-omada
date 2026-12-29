#!/usr/bin/env bash
# Runs the TestAccDocker tests against a real Omada controller: starts one in Docker,
# sets it up, runs the tests and removes it. Needs docker, curl and terraform.
#
#   scripts/testacc-docker.sh                                  # all of them
#   scripts/testacc-docker.sh -run '^TestAccDockerMDNS'        # `go test` arguments
#   KEEP=1 scripts/testacc-docker.sh                           # leave the controller running
#
# It has no devices: whatever needs an adopted gateway, switch or AP can't be
# tested here. The web port is published on 127.0.0.1 only and the discovery
# ports not at all, so it can't find or adopt devices on your network.
set -euo pipefail
cd "$(dirname "$0")/.."

# 6.3.0.112. Pinned by digest, for amd64 and arm64.
IMAGE=${IMAGE:-mbentley/omada-controller@sha256:cae79299b4fd9b6412e4e9719b1405f46a1303c5623ae5f31aed2a414addb3e4}
PORT=${PORT:-18043}
NAME=omada-testacc-$PORT
URL=https://127.0.0.1:$PORT

cleanup() {
  if [ -n "${KEEP:-}" ]; then
    echo "Still running: $URL, user $USERNAME, password $PASSWORD"
    echo "Remove it with: docker rm -f -v $NAME"
  else
    docker rm -f -v "$NAME" >/dev/null
  fi
}

# The controller refuses passwords that repeat a character back to back.
password() { echo "Tq7!$(openssl rand -hex 16 | tr -s 'a-f0-9')"; }

api() { curl -sSk --noproxy '*' --max-time 60 "$@"; }

# post <path> <<<body — fails unless the controller answers errorCode 0.
post() {
  local answer
  answer=$(api -H 'Content-Type: application/json' --data @- "$URL$1")
  case $answer in
    *'"errorCode":0,'*) ;;
    *) echo "POST $1: $answer" >&2; return 1 ;;
  esac
}

USERNAME=terraform
PASSWORD=$(password)

# The port inside must match the one outside, or the controller misbehaves.
docker run -d --name "$NAME" --memory 3g --ulimit nofile=4096:8192 \
  -p "127.0.0.1:$PORT:$PORT" -e MANAGE_HTTPS_PORT="$PORT" "$IMAGE" >/dev/null
trap cleanup EXIT

echo "Waiting for the controller..."
for _ in $(seq 180); do
  info=$(api "$URL/api/info" 2>/dev/null || true)
  case $info in *omadacId*) break ;; esac
  sleep 1
done
case $info in
  *omadacId*) ;;
  *) echo "The controller didn't start:" >&2; docker logs --tail 20 "$NAME" >&2; exit 1 ;;
esac

# The two calls of the first-run wizard: the admin account, then the site.
post /api/v2/anon/local/register <<JSON
{"username": "$USERNAME", "password": "$PASSWORD", "email": "terraform@example.com", "language": 1}
JSON
post /api/v2/anon/cmd/wizardConfig <<JSON
{"controllerName": "Acceptance tests", "region": "United States", "timeZone": "UTC", "language": 1,
 "expImprove": false, "controllerNotification": false, "cloudFirmwareDetection": false, "deviceList": [],
 "site": {"siteName": "Live", "scenario": "Home", "timeZone": "UTC", "region": "United States",
          "type": 0, "supportES": false, "supportL2": true},
 "deviceAccountSetting": {"username": "devices", "password": "$(password)"}}
JSON
version=${info#*\"controllerVer\":\"}
echo "Ready after ${SECONDS}s: controller ${version%%\"*}"

# Settings for another controller must not leak into the tests.
unset "${!OMADA_@}"
export OMADA_DOCKER_URL=$URL OMADA_DOCKER_USERNAME=$USERNAME OMADA_DOCKER_PASSWORD=$PASSWORD TF_ACC=1
[ $# -gt 0 ] || set -- -run '^TestAccDocker'
go test ./internal/provider -v -count=1 -timeout 10m "$@"

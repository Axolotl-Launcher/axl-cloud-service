#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Axolotl Team
# SPDX-License-Identifier: AGPL-3.0-or-later

# Install as a root-owned SSH forced command with sudo; never run it from a checkout as root.
set -euo pipefail
umask 077

docs_only() {
    git diff --quiet "$1" "$2" -- . \
        ':(exclude)README.md' ':(exclude)deploy/README.md' \
        ':(exclude,glob)apps/*/README.md' ':(exclude,glob)packages/**/README.md' \
        ':(exclude,glob)docs/**'
}

if [[ $# -eq 3 && $1 == --docs-only ]]; then
    docs_only "$2" "$3"
    exit
fi

live=/opt/axl-cloud-service
state=/var/lib/axl-cloud-deploy
overlay=/etc/axl-cloud/compose.openresty.yaml
ingress=/etc/axl-cloud/active-gateway.conf
nginx=/www/server/openresty/nginx/sbin/nginx
repo=https://github.com/Axolotl-Launcher/axl-cloud-service.git
registry=ghcr.io/axolotl-launcher/axl-cloud-service
branch=refs/heads/production
control=(announcements updates assets mirrors security news analytics news-pipeline axoadmin)
control_ports=(8081 8082 8083 8084 8085 8086 8087 8088 3000)
readers=(gateway announcements updates assets mirrors security news axoadmin)
reader_ports=(8080 8081 8082 8083 8084 8085 8086 3000)

[[ $EUID -eq 0 && $# -eq 0 ]] || exit 2
for config in "$live/deploy/.env" "$live/deploy/routing/routing.json" "$overlay" "$ingress"; do
    test -r "$config"
done
if [[ ${SSH_ORIGINAL_COMMAND:-} == check ]]; then
    docker compose version
    printf 'Production deployment endpoint ready\n'
    exit 0
fi
[[ ${SSH_ORIGINAL_COMMAND:-} =~ ^deploy\ ([a-f0-9]{64})$ ]] || exit 2
revision=${BASH_REMATCH[1]}

install -d -m 0700 "$state" "$state/releases"
exec 9>"$state/lock"
flock 9

objects=$state/source.git
if [[ ! -f "$objects/HEAD" ]]; then git init --bare --object-format=sha256 "$objects"; fi
eligible_revision() {
    local -a fetch_args=(--no-tags)
    local actual status
    if [[ $(git -C "$objects" rev-parse --is-shallow-repository) == true ]]; then
        fetch_args+=(--unshallow)
    fi
    git -C "$objects" fetch "${fetch_args[@]}" "$repo" "$branch"
    actual=$(git -C "$objects" rev-parse FETCH_HEAD)
    if [[ "$actual" == "$revision" ]]; then return; fi
    if git -C "$objects" merge-base --is-ancestor "$revision" "$actual"; then
        if (cd "$objects" && docs_only "$revision" "$actual"); then return; else status=$?; fi
        if [[ "$status" != 1 ]]; then exit "$status"; fi
    fi
    printf 'Skipping superseded deployment %s (production is %s)\n' "$revision" "$actual"
    exit 0
}
eligible_revision

case $(cat "$ingress") in
    'server 127.0.0.1:18088;') old_port=18088; slot=blue; port=18089; management=19089 ;;
    'server 127.0.0.1:18089;') old_port=18089; slot=green; port=18090; management=19090 ;;
    'server 127.0.0.1:18090;') old_port=18090; slot=blue; port=18089; management=19089 ;;
    *) printf 'Unknown production ingress target\n' >&2; exit 1 ;;
esac
if ps -eo args | grep -E '[n]ginx: worker process is shutting down' >/dev/null; then
    printf 'Wait for old OpenResty workers to drain before reusing a slot\n' >&2
    exit 1
fi

read -r -t 15 actor
read -r -t 15 token
[[ "$actor" =~ ^[a-zA-Z0-9-]+(\[bot\])?$ && -n "$token" ]] || exit 2

candidate=$(mktemp -d "$state/releases/$revision.XXXXXX")
export DOCKER_CONFIG
DOCKER_CONFIG=$(mktemp -d "$state/docker.XXXXXX")
previous=$live
if [[ -L "$state/current" ]]; then previous=$(readlink -f "$state/current"); fi
ingress_changed=false
control_changed=false

compose() {
    local root=$1 images=$2
    shift 2
    docker compose --project-name axl-cloud --env-file "$live/deploy/.env" \
        -f "$root/deploy/compose.yaml" -f "$overlay" \
        -f "$root/deploy/observability/compose.yaml" -f "$images" "$@"
}

apply_control() {
    compose "$1" "$2" up -d --no-deps --no-build --pull never --remove-orphans=false --wait --wait-timeout 120 "${control[@]}"
}

ready() {
    local ip path=/readyz
    ip=$(docker inspect -f '{{(index .NetworkSettings.Networks "axl-cloud_edge").IPAddress}}' "axl-cloud-$1-1") || return
    if [[ "$1" == *axoadmin ]]; then path=/api/health; fi
    curl --fail --silent --show-error --max-time 4 --retry 5 --retry-delay 2 --retry-all-errors \
        "http://$ip:$2$path" > /dev/null
}

read_path() {
    local target=$1 host=$2 path=$3 code
    local -a args=(-sS --max-time 8 -o /dev/null -w '%{http_code}')
    if [[ "$target" == tls ]]; then
        args+=(--resolve "$host:443:127.0.0.1" "https://$host$path")
    else
        args+=(-H "Host: $host" "http://127.0.0.1:$target$path")
    fi
    code=$(curl "${args[@]}") || return
    if [[ "$code" != 200 ]]; then
        printf 'Probe %s%s through %s returned %s\n' "$host" "$path" "$target" "$code" >&2
        return 1
    fi
}

probe_gateway() {
    read_path "$1" update.axlmc.org /api/versions &&
        read_path "$1" admin.axlmc.org '/api/public/announcements?version=11&channel=stable' &&
        read_path "$1" api.axlmc.org '/v1/security/feed?source=auto&launcher_version=1.11.6' &&
        read_path "$1" api.axlmc.org /v1/news/feed
}

probe_release() {
    local -a args=(--fail --silent --show-error --max-time 5)
    if [[ "$1" == tls ]]; then
        args+=(--resolve api.axlmc.org:443:127.0.0.1 https://api.axlmc.org/healthz)
    else
        args+=("http://127.0.0.1:$1/healthz")
    fi
    local attempt body
    for attempt in {1..10}; do
        if body=$(curl "${args[@]}") && python3 -c \
            'import json, sys; sys.exit(json.load(sys.stdin).get("version") != sys.argv[1])' "$revision-$slot" <<< "$body"; then
            return
        fi
        sleep 1
    done
    printf 'Gateway did not report release %s through %s\n' "$revision" "$1" >&2
    return 1
}

switch_ingress() {
    local next
    next=$(mktemp "${ingress}.XXXXXX") || return
    printf 'server 127.0.0.1:%s;\n' "$1" > "$next" && mv -f "$next" "$ingress" &&
        "$nginx" -t && "$nginx" -s reload
}

finish() {
    local status=$?
    trap - EXIT
    if "$control_changed"; then
        printf 'Restoring previous control-plane containers\n' >&2
        if ! apply_control "$previous" "$candidate/rollback.yaml"; then
            printf 'Control-plane rollback failed; inspect the axl-cloud project\n' >&2
        fi
    fi
    if "$ingress_changed"; then
        printf 'Restoring the previous listening gateway on port %s\n' "$old_port" >&2
        if ! switch_ingress "$old_port" || ! probe_gateway tls; then
            printf 'Ingress rollback failed; inspect OpenResty and the previous slot\n' >&2
        fi
    fi
    rm -rf -- "$DOCKER_CONFIG"
    exit "$status"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

git -C "$objects" archive "$revision" deploy | tar -xf - -C "$candidate"
printf '%s\n' "$token" | docker login ghcr.io --username "$actor" --password-stdin
unset token

write_slot() {
    local app=$1 image=$2
    printf '  %s-%s:\n    extends:\n      file: deploy/compose.yaml\n      service: %s\n    image: %s\n    depends_on: !reset []\n' "$slot" "$app" "$app" "$image"
    case "$app" in
        gateway)
            printf '    ports: !override\n      - "127.0.0.1:%s:8080"\n      - "127.0.0.1:%s:9090"\n' "$port" "$management"
            printf '    volumes: !override\n      - %s/deploy/routing:/etc/axl-cloud:ro\n' "$live"
            printf '    environment:\n      GATEWAY_READ_SLOT: %s\n      SERVICE_VERSION: "%s-%s"\n' "$slot" "$revision" "$slot" ;;
        updates) printf '    environment:\n      UPDATES_PUBLISHER_ENABLED: "false"\n' ;;
        assets)
            printf '    volumes: !override\n      - distdata:/data/dist:ro\n    environment:\n      ASSETS_READ_ONLY: "true"\n' ;;
        axoadmin)
            printf '    environment:\n      ANNOUNCEMENTS_ORIGIN: http://%s-announcements:8081\n      PROMETHEUS_ORIGIN: http://prometheus:9090\n' "$slot" ;;
        mirrors) printf '    environment:\n      UPDATES_INTERNAL_URL: http://%s-updates:8082\n' "$slot" ;;
    esac
}

slot_compose() {
    docker compose --project-name axl-cloud --env-file "$live/deploy/.env" -f "$candidate/slot.yaml" "$@"
}

cat > "$candidate/slot.yaml" <<'YAML'
networks:
  edge:
    external: true
    name: axl-cloud_edge
volumes:
  distdata:
    external: true
    name: axl-cloud_distdata
services:
YAML
printf 'services:\n' > "$candidate/images.yaml"
printf 'services:\n' > "$candidate/rollback.yaml"
declare -A digests
for app in gateway "${control[@]}"; do
    image="$registry/$app:$revision"
    docker pull "$image"
    [[ $(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") == "$revision" ]]
    digests[$app]=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$image" | grep -m1 -F "$registry/$app@sha256:")
    if [[ "$app" == gateway ]]; then continue; fi
    old_image=$(docker inspect -f '{{.Image}}' "axl-cloud-$app-1")
    old_tag="axl-cloud-rollback/$app:previous"
    docker tag "$old_image" "$old_tag"
    printf '  %s:\n    image: %s\n' "$app" "${digests[$app]}" >> "$candidate/images.yaml"
    printf '  %s:\n    image: %s\n' "$app" "$old_tag" >> "$candidate/rollback.yaml"
done
for app in "${readers[@]}"; do write_slot "$app" "${digests[$app]}" >> "$candidate/slot.yaml"; done
compose "$candidate" "$candidate/images.yaml" config --quiet
compose "$previous" "$candidate/rollback.yaml" config --quiet
slot_compose config --quiet
slot_compose up -d --no-deps --no-build --pull never --remove-orphans=false --wait --wait-timeout 120
for i in "${!readers[@]}"; do ready "$slot-${readers[i]}" "${reader_ports[i]}"; done
probe_release "$port"
probe_gateway "$port"
eligible_revision

ingress_changed=true
switch_ingress "$port"
probe_release tls
probe_gateway tls
control_changed=true
apply_control "$candidate" "$candidate/images.yaml"
for i in "${!control[@]}"; do ready "${control[i]}" "${control_ports[i]}"; done
probe_release tls
probe_gateway tls
printf '%s\n' "$port" > "$candidate/gateway-port"
printf '%s\n' "$management" > "$candidate/gateway-management-port"
printf '%s\n' "$old_port" > "$candidate/previous-gateway-port"
ln -s "$previous" "$candidate/previous"
ln -s "$candidate" "$candidate/active"
mv -Tf "$candidate/active" "$state/current"
control_changed=false
ingress_changed=false
printf 'Production is serving %s on the %s read slot\n' "$revision" "$slot"

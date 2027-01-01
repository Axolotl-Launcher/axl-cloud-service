#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Axolotl Team
# SPDX-License-Identifier: AGPL-3.0-or-later

# Install as a root-owned SSH forced command with sudo; never run it from a checkout as root.
set -euo pipefail
umask 077

live=/opt/axl-cloud-service
state=/var/lib/axl-cloud-deploy
overlay=/etc/axl-cloud/compose.openresty.yaml
repo=https://github.com/Axolotl-Launcher/axl-cloud-service.git
registry=ghcr.io/axolotl-launcher/axl-cloud-service
branch=refs/heads/production
services=(announcements updates assets mirrors security news analytics news-pipeline axoadmin gateway)
ports=(8081 8082 8083 8084 8085 8086 8087 8088 3000 8080)

[[ $EUID -eq 0 && $# -eq 0 ]] || exit 2
for config in "$live/deploy/.env" "$live/deploy/routing/routing.json" "$overlay"; do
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
git -C "$objects" fetch --no-tags --depth=1 "$repo" "$branch"
actual=$(git -C "$objects" rev-parse FETCH_HEAD)
if [[ "$actual" != "$revision" ]]; then
    printf 'Skipping superseded deployment %s (production is %s)\n' "$revision" "$actual"
    exit 0
fi

read -r -t 15 actor
read -r -t 15 token
[[ "$actor" =~ ^[a-zA-Z0-9-]+(\[bot\])?$ && -n "$token" ]] || exit 2

candidate=$(mktemp -d "$state/releases/$revision.XXXXXX")
export DOCKER_CONFIG
DOCKER_CONFIG=$(mktemp -d "$state/docker.XXXXXX")
previous=$live
if [[ -L "$state/current" ]]; then previous=$(readlink -f "$state/current"); fi
rollback=false

compose() {
    local root=$1 images=$2
    shift 2
    docker compose --project-name axl-cloud --env-file "$live/deploy/.env" \
        -f "$root/deploy/compose.yaml" -f "$overlay" \
        -f "$root/deploy/observability/compose.yaml" -f "$images" "$@"
}

apply() {
    compose "$1" "$2" up -d --no-deps --no-build --pull never --wait --wait-timeout 120 "${services[@]}"
}

health() {
    local index app ip path
    for index in "${!services[@]}"; do
        app=${services[index]}
        ip=$(docker inspect -f '{{(index .NetworkSettings.Networks "axl-cloud_edge").IPAddress}}' "axl-cloud-$app-1") || return
        path=/readyz
        if [[ "$app" == axoadmin ]]; then path=/api/health; fi
        curl --fail --silent --show-error --max-time 4 --retry 5 --retry-delay 2 --retry-all-errors \
            "http://$ip:${ports[index]}$path" > /dev/null || return
    done
    curl --fail --silent --show-error --max-time 8 -H 'Host: update.axlmc.org' \
        http://127.0.0.1:18088/api/versions > /dev/null || return
    curl --fail --silent --show-error --max-time 8 -H 'Host: admin.axlmc.org' \
        'http://127.0.0.1:18088/api/public/announcements?version=11&channel=stable' > /dev/null
}

finish() {
    local status=$?
    trap - EXIT
    if "$rollback"; then
        printf 'Deployment failed; restoring previous application containers\n' >&2
        if ! apply "$previous" "$candidate/rollback.yaml" || ! health; then
            printf 'Application rollback failed; inspect the axl-cloud project on the host\n' >&2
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

write_image() {
    printf '  %s:\n    image: %s\n' "$1" "$2"
    if [[ "$1" == gateway ]]; then
        printf '    volumes:\n      - %s/deploy/routing:/etc/axl-cloud:ro\n' "$live"
    fi
}

printf 'services:\n' > "$candidate/images.yaml"
printf 'services:\n' > "$candidate/rollback.yaml"
for app in "${services[@]}"; do
    image="$registry/$app:$revision"
    docker pull "$image"
    [[ $(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") == "$revision" ]]
    digest=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$image" | grep -m1 -F "$registry/$app@sha256:")
    old_image=$(docker inspect -f '{{.Image}}' "axl-cloud-$app-1")
    old_tag="axl-cloud-rollback/$app:previous"
    docker tag "$old_image" "$old_tag"
    write_image "$app" "$digest" >> "$candidate/images.yaml"
    write_image "$app" "$old_tag" >> "$candidate/rollback.yaml"
done
compose "$candidate" "$candidate/images.yaml" config --quiet
compose "$previous" "$candidate/rollback.yaml" config --quiet

tip=$(git ls-remote --exit-code "$repo" "$branch")
if [[ ${tip%%$'\t'*} != "$revision" ]]; then
    printf 'Skipping superseded deployment %s\n' "$revision"
    exit 0
fi

rollback=true
apply "$candidate" "$candidate/images.yaml"
health
ln -s "$candidate" "$candidate/active"
mv -Tf "$candidate/active" "$state/current"
rollback=false
printf 'Production is serving %s\n' "$revision"

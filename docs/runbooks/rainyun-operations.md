<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Rainyun production operations

## Production entry points

Public traffic reaches OpenResty on Rainyun. The Compose project is `axl-cloud`.
OpenResty selects the bootstrap listener on `127.0.0.1:18088`, the blue
listener on `127.0.0.1:18089`, or the green listener on `127.0.0.1:18090`.

| Host               | Request path                                                        | Destination                                     |
| ------------------ | ------------------------------------------------------------------- | ----------------------------------------------- |
| `api.axlmc.org`    | `/healthz`, `/readyz`, `/v1/*`                                      | Gateway and the service for each route class    |
| `update.axlmc.org` | `/latest`, `/api/*`, `/v1/updates/*`, version and policy admin APIs | `updates`                                       |
| `dist.axlmc.org`   | `/dist/*` through Cloudflare                                        | `assets`, with GitHub fallback for pruned files |
| `admin.axlmc.org`  | `/api/public/announcements` and the GitHub OAuth-protected UI       | `axoadmin`, which calls internal service APIs   |

The legacy update service is retired. Its systemd unit is disabled, and the
update and assets `legacy` routing slots were removed. Restore application
releases through `production`. Sponsors and Telemetry are external integrations
awaiting upstream configuration. The News API is live, with scheduled news
translation disabled pending a production provider.

## Find the running release

Use an authorized shell on Rainyun. The runtime environment and routing stay in
`/opt/axl-cloud-service/deploy/`. The installed deploy command is
`/usr/local/sbin/axl-cloud-deploy`. The `current` link points to the last release
that passed deployment verification. Each release contains its Compose files and
an `images.yaml` override with the exact image digests. OpenResty configuration
lives under `/www/server/openresty/nginx/conf/sites-enabled/`.

```sh
LIVE=/opt/axl-cloud-service
RELEASE=$(readlink -f /var/lib/axl-cloud-deploy/current)
test -f "$RELEASE/images.yaml"

production_compose() {
    docker compose --project-name axl-cloud --env-file "$LIVE/deploy/.env" \
        -f "$RELEASE/deploy/compose.yaml" -f /etc/axl-cloud/compose.openresty.yaml \
        -f "$RELEASE/deploy/observability/compose.yaml" -f "$RELEASE/images.yaml" "$@"
}

basename "$RELEASE"
production_compose ps
production_compose config --quiet
cd "$LIVE"
cat /etc/axl-cloud/active-gateway.conf
MANAGEMENT=9090
if [ -f "$RELEASE/gateway-management-port" ]; then
    MANAGEMENT=$(cat "$RELEASE/gateway-management-port")
fi
node deploy/scripts/route.mjs status --gateway "http://127.0.0.1:$MANAGEMENT"
```

Run `production_compose config --quiet` when checking the Compose files because
the expanded configuration includes service credentials. Compare the release
SHA with the `org.opencontainers.image.revision` label on running application
containers. Compare the on-disk routing revision with the gateway's loaded
revision. During bootstrap use `127.0.0.1:9090` for routing management.
After switching, the blue and green management listeners are `19089` and
`19090`. If an operator moves the ingress manually, use the management port
corresponding to the listener in `active-gateway.conf`.

## Release and recover

Before deploying the GitHub OAuth release, configure
the [OAuth App and runtime variables](../../apps/axoadmin/README.md#github-oauth-setup)
together on Rainyun and recreate the AxoAdmin container. OpenResty must
forward the public host and set `X-Forwarded-Proto` to
`https`. Verify login, a protected page and logout before retiring the admin
Cloudflare Access policy. Restore that policy and its previous environment
settings before rolling back to a build that requires Access.

1. Push the intended signed commit to `production`. The
   [production workflow](../../.github/workflows/production.yml) runs CI.
   A documentation-only diff skips image publication and SSH deployment.
   For an application release the workflow publishes all ten images to GHCR and
   sends the SHA to Rainyun. A newer deployment-affecting commit supersedes an
   in-flight request. A newer documentation-only commit can coexist with it.
2. In the Actions log, confirm that `Deploy to Rainyun` reports
   `Production is serving <commit SHA>`. Check the host's `current` link and the
   public probes below. An SSH failure belongs to the `production` environment's
   restricted deploy key and pinned host key. A GHCR failure belongs to the
   build or pull job and its package permissions.
3. If startup or readiness fails after the switch begins, the host script tries
   to restore the previous application containers. Check the deploy log for the
   rollback result and retest the public endpoints. If a release passes startup
   but has a functional regression, revert the offending commit on `production`
   and push the revert to run the same checks and deployment path.

The deployer starts the inactive gateway and its read services, verifies readiness,
then reloads OpenResty and checks the release SHA through production TLS. The old
read slot stays running, and a slot is not reused while old OpenResty workers are
draining. The update publisher, the assets writer and the remaining singleton
services are updated after the read cutover. Control-plane requests can still see
an interruption during their update. Both slots use the same database and live
routing directory. The read assets mount is protected by a read-only bind and
the read replica of updates leaves publishing to the singleton worker. Startup
migrations must remain compatible with the prior release because switching a
listener leaves database migrations in place. If an incident begins with a routing change, inspect
`deploy/routing/routing-history.jsonl`, verify the intended profile with
`route.mjs verify <class> <profile>`, then use `route.mjs set <class> <profile>`
and confirm the loaded revision. A rollback target needs a verified live
upstream. See [deployment setup](../../deploy/README.md#rainyun-deployments)
for the SSH account and environment variables.

### Prepare the ingress for blue-green deployments

1. Reserve loopback ports `18089`, `18090`, `19089`, and `19090`, and confirm
   the existing `18088` gateway is healthy. Back up the OpenResty vhosts and
   configuration before editing them.
2. In the OpenResty HTTP context, install the following named upstream. Create
   `/etc/axl-cloud/active-gateway.conf` with `server 127.0.0.1:18088;` on its
   own line. Update the existing `proxy_pass http://127.0.0.1:18088;` directives
   in the API, admin, update and distribution vhosts to point to
   `http://axl_cloud_gateway`. Validate the configuration with `nginx -t`, reload
   it, and verify the existing public paths through the bootstrap gateway.

```nginx
upstream axl_cloud_gateway {
    include /etc/axl-cloud/active-gateway.conf;
}
```

3. Install the updated root-owned deploy command using
   [the deployment setup](../../deploy/README.md#rainyun-deployments). Apply the
   updated Prometheus and Alloy configurations to the monitoring stack. Each
   gateway slot has a scrape target. Alloy keeps the existing `service`
   labels and adds the `slot` label for blue and green. An uncreated slot is
   down until its first release. Keep the existing Postgres and distribution
   volumes.

For a listener-only emergency rollback, serialize the operation with
`/var/lib/axl-cloud-deploy/lock`. Read the previous listener from
`/var/lib/axl-cloud-deploy/current/previous-gateway-port` and confirm it is one of
the three reserved ports and passes the read probes. Atomically replace the
`server` line in `active-gateway.conf`, then run `nginx -t` and reload. Restore
the saved include and reload if verification fails. The `current` release still
describes the control-plane images after a listener-only rollback.

## Verify and trace public traffic

Run these probes from outside Rainyun. Use a recent stored `.sig` for the
distribution probe. The query string helps correlate a fresh CDN request.

```sh
curl -fsS -D - -o /dev/null \
    'https://api.axlmc.org/v1/security/feed?source=auto&launcher_version=1.11.6'
curl -fsS -D - -o /dev/null \
    'https://update.axlmc.org/latest?channel=release&platform=windows-x86_64&current_version=1.9.5'
curl -fsS -D - -o /dev/null \
    'https://admin.axlmc.org/api/public/announcements?version=11&channel=stable'
curl -fsS -D - -o /dev/null -r 0-15 "$SMOKE_ASSET_URL?probe=$(date +%s)"
```

Use UTC timestamps and the response `X-Request-ID` to correlate gateway and
downstream request logs. For example, on Rainyun, set `REQUEST_ID` from a public
probe and run:

```sh
for app in gateway updates security assets; do
    docker logs --since 10m "axl-cloud-$app-1" 2>&1 | grep -F -- "$REQUEST_ID"
done
```

| Observation                         | Where to look next                                                                                                                                                                                        |
| ----------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Public TLS error, or no gateway log | Check public DNS, CDN status and OpenResty access/error logs. A host-local `curl --resolve api.axlmc.org:443:127.0.0.1 https://api.axlmc.org/readyz` tests TLS and OpenResty independently of public DNS. |
| Gateway `502`/`504`                 | Check the loaded route class and profile, the target container's `/readyz`, and its logs in the same UTC window.                                                                                          |
| `429` or unexpected `4xx`           | Check the gateway error code, route and request context. Direct-origin artifact requests can correctly return `403` because `/dist/*` requires the Cloudflare path.                                       |
| Successful response at CDN only     | `HIT` can be served without an origin request. On a `MISS`, the CDN can fetch `200` from origin and return `206` to a Range client. Compare `X-Request-ID`, cache status and response lengths.            |
| Missing AxoAdmin downstream trace   | The public announcement response and `admin.ui` gateway log verify the request to the admin route. AxoAdmin may not emit a matching downstream request ID. Report each verified hop explicitly.           |

Normal responses include `/latest` `204` for no update, conditional `304`, a
GitHub `302` for pruned historical artifacts, and a `303` redirect to `/login`
on anonymous visits to the admin UI. Anonymous `/api/admin/session` requests
return JSON `401`. While the Cloudflare Access edge policy is active, a public
probe of either URL can receive its `302` before reaching AxoAdmin.
Check certificate coverage and
expiry with `certbot certificates` and renewal with `systemctl list-timers
certbot.timer`. The renewal deploy hook reloads OpenResty.

## Inspect metrics and logs

Grafana listens on `127.0.0.1:13000` and is available through an authorized SSH
tunnel. Open **Axolotl Cloud Overview**. Prometheus scrapes the core services
and read-slot gateways every 30 seconds. Loki receives `axl-cloud` container logs from Alloy. The
AxoAdmin workbench shows traffic totals from Analytics and current Prometheus
scrape health. Compare sources over the same time window.

```promql
sum by (route_class, status) (increase(http_requests_total{service="axl-gateway"}[15m]))
```

Use this for trends, including `5xx` and `429`, and the request logs for exact
counts and per-request correlation. Record UTC window boundaries, probe count,
and the number of traced origin requests. Gateway metrics cover requests that
reach the gateway. Cache hits handled at the edge and Access redirects can fall
outside that count. Share sanitized summaries because logs can contain client
addresses.

## Back up state

The state to recover is the `axl_cloud` Postgres database, the `axl-cloud_distdata`
volume, the live routing configuration, and host configuration and credentials.
Keep backups in protected storage outside the host and verify the copy and
restore procedure. Verify that recurring backups are configured before relying
on them. This is a manual Postgres export using an authorized host shell:

```sh
umask 077
backup_dir=$(mktemp -d)
docker exec axl-cloud-db-1 pg_dump -U axl -Fc -d axl_cloud > "$backup_dir/axl_cloud.dump"
docker exec -i axl-cloud-db-1 pg_restore --list < "$backup_dir/axl_cloud.dump" > "$backup_dir/contents.txt"
```

Check both command exit statuses, copy the archive to protected storage, and
test restoring into an isolated Postgres instance. Keep the dist volume and the
database manifests together when planning recovery. Manifests preserve artifact
state and historical fallbacks. The retired system's export is a separate
archive and does not contain subsequent production writes.

# lunch-notification

Long-running container that, once a day at RUN_AT in TIMEZONE, reads tomorrow's menu from a self-hosted menu app (menu_v2.0) over its HTTP API with an OAuth2 access token (client credentials grant), and ensures one Google Task per meal ("Pranzo: <dishes>", "Cena: <dishes>") due tomorrow.

It lists the saved weeks (`GET /menu/settimane`), picks the one that covers tomorrow (a week is 7 days from its start date, which can be any weekday; if several cover it, the latest start wins), reads it (`GET /menu/settimane/{start}`) and creates one task per meal. The dishes of a meal are joined with " + " (e.g. `Pranzo: Roastbeef + Piselli e purè`). Meals with no dishes, and meals marked with 0 people, are skipped. Placeholders that the menu app saves for slots it could not fill (`Manca ...`) are kept in the task title. If no saved week covers tomorrow, no task is created and it is only logged. Google is used only for Google Tasks.

It is idempotent (re-runs never duplicate tasks) and catches up on startup if today's RUN_AT already passed. Subcommands: `serve` (default), `run-once` (single immediate run) and `auth` (one-time OAuth consent).

## Architecture

- Ports live in `internal/reminder`: `PlanSource` (reads the menu) and `TaskWriter` (creates the tasks).
- Adapters: `internal/menuapi` (PlanSource) and `internal/gtasks` (TaskWriter), selected in `cmd/lunch-notification` by the `SOURCE` and `TASKS` env vars.
- To add a new adapter: implement `PlanSource` or `TaskWriter` in a new `internal/<name>` package.
- Register it in the selection switch in `cmd/lunch-notification`.
- Select it with the matching env value (`SOURCE=<name>` or `TASKS=<name>`).

## Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| RUN_AT | 20:00 | Daily run time, HH:MM |
| TIMEZONE | Europe/Rome | IANA timezone for RUN_AT |
| SOURCE | menu | Plan source adapter |
| TASKS | gtasks | Task writer adapter |
| MENU_URL | none | Base URL of the menu app, e.g. `https://menu.example.com`; required for menu |
| MENU_TOKEN_URL | none | OAuth2 token endpoint, for Keycloak `https://<host>/realms/<realm>/protocol/openid-connect/token`; required for menu |
| MENU_CLIENT_ID | none | OAuth2 client ID; required for menu |
| MENU_CLIENT_SECRET | none | OAuth2 client secret; required for menu |
| TASKLIST_ID | @default | Google Tasks list |
| GOOGLE_CREDENTIALS_FILE | /data/credentials.json | OAuth client JSON |
| GOOGLE_TOKEN_FILE | /data/token.json | OAuth token written by `auth` |

## Google Cloud setup

Free, no billing needed.

1. Create a Google Cloud project.
2. Enable the Google Tasks API, or run `gcloud services enable tasks.googleapis.com --project <id>`.
3. Google Auth Platform -> Overview -> Get started: app name `lunch-notification`, your email as support and contact email, audience **External**.
4. Branding -> App domain (required to publish), served by GitHub Pages from `docs/` on `main`. Leave the app logo empty: uploading one triggers verification.
   - Application home page: `https://orfeo42.github.io/-lunch-notification/`
   - Privacy policy: `https://orfeo42.github.io/-lunch-notification/privacy.html`
   - Terms of service: `https://orfeo42.github.io/-lunch-notification/terms.html`
   - Authorized domain: `orfeo42.github.io`
5. Audience -> **Publish app** so the status is **In production**. Warning: in "Testing" the refresh token expires after 7 days and the job stops silently. Skip the verification prompt; an unverified app works for your own account.
6. Clients -> Create client -> Desktop app -> download the JSON into the repo root as `credentials.json` (rename the downloaded `client_secret_*.json`).

## One-time auth (on a laptop with a browser)

Requires [just](https://github.com/casey/just) and Go.

1. Run `just auth` from the repo root. Paths default to `credentials.json` and `token.json`; override with `just auth <credentials> <token>`.
2. Open the printed URL and sign in with the Google account that owns the tasks.
3. On "Google hasn't verified this app" click **Advanced -> Go to lunch-notification (unsafe)**, then allow the Tasks permission.
4. The browser tab shows "Authorization complete" and `token.json` is written. The recipe sets both files to mode `600`.
5. Put `credentials.json` and `token.json` into the cluster Secret (see Deployment). Never commit them.

If the job logs `invalid_grant`, the token was revoked or expired: run `just auth` again and update the Secret in the cluster repo with the new `token.json`.

## Deployment

The app runs on the owner's k3s home cluster, deployed by Flux from a separate private repo.

When a GitHub release `vX.Y.Z` is published, CI publishes the amd64 image `ghcr.io/orfeo42/lunch-notification:X.Y.Z` and the Helm chart `oci://ghcr.io/orfeo42/charts/lunch-notification:X.Y.Z`.

The chart lives in `deploy/chart/` (bjw-s common library) and expects two existing Secrets: `lunch-notification-secrets` with keys `credentials.json` and `token.json`, and `lunch-notification-oidc` with keys `client-id` and `client-secret`. `MENU_URL` and `MENU_TOKEN_URL` are set in the cluster values. After `just auth` produces a new `token.json`, the Secret in the cluster repo must be updated.

### Upgrading from 2.0.0

The menu app must accept this app's Keycloak token from the moment the new version runs. Its login proxy must let bearer tokens through (oauth2-proxy `skip-jwt-bearer-tokens`), and the token must carry the menu client in its audience and the menu access role. The Keycloak client must not have the `email` scope: with it the token says that the e-mail address is not verified, and oauth2-proxy refuses it. While menu still asks for HTTP Basic, every run of the new version fails with 401; once menu is behind the login proxy, every run of 2.0.0 does. A failed run is not retried until the next day, so switch both in the same change and check with `just run-once-cluster`.

In the cluster repo, make all of these in the same change: create the Secret `lunch-notification-oidc` with `client-id` and `client-secret`, set `MENU_TOKEN_URL` in the cluster values, remove `menu-username` and `menu-password` from `lunch-notification-secrets` and bump the chart version. Without the new Secret the new pod does not start.

### Upgrading from 1.0.0

The menu app must accept bearer tokens first or in the same change, as described in "Upgrading from 2.0.0".

1. In the cluster repo, make all of these in the same change: create the Secret `lunch-notification-oidc` with `client-id` and `client-secret`, replace `SHEET_ID` with `MENU_URL` and `MENU_TOKEN_URL` in the cluster values (use `https://` for both, so that the client secret and the token are not sent in clear text) and bump the chart version. Without the new Secret the new pod does not start.
2. Roll out before RUN_AT. A start after RUN_AT runs the job at once, and tasks already created from the old source for tomorrow stay next to the new ones because their titles differ.
3. A token issued by 1.0.0 keeps the old Google Sheets read permission. It keeps working. To drop that permission, revoke the app in the Google Account's third-party connections, run `just auth` again and update the Secret.

## Manual run

Run once immediately, outside the schedule. It ensures tomorrow's tasks with the same config and secrets, then exits; existing tasks are not duplicated.

- From your machine: `just run-once-cluster` (default kube context `homelab`; override with `just run-once-cluster <context>`).

## Development

- `just test` regenerates the mocks and runs the tests; scope with `just test ./internal/gtasks/...`.
- Mocks are generated with [moq](https://github.com/matryer/moq), pinned as a Go tool in `go.mod` (`go tool moq`), via `//go:generate` directives. They are gitignored: run `just gen-mocks` after a fresh clone or an interface change.

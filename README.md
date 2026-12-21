# M-CMP WEB Console

This repository provides a Multi-Cloud WEB Console.

A sub-system of [M-CMP platform](https://github.com/m-cmp/docs/tree/main) to deploy and manage Multi-Cloud Infrastructures.

This document is written for M-CMP platform v1.0.

## Overview

The MC-WEB-CONSOLE multi-cloud management portal and open interfaces include several features. Firstly, the multi-cloud management platform provides open APIs, facilitating integration with various cloud services. Secondly, a user portal for the multi-cloud management platform is provided, allowing general users to efficiently manage their cloud resources. Lastly, an administrator portal for the multi-cloud management platform enables administrators to monitor and control the entire cloud environment. These portals and interfaces are designed to maximize management efficiency in a multi-cloud environment and enhance convenience for both users and administrators.

- Multi-cloud management portal and open interfaces
    - User portal of the multi-cloud management platform
    - Administrator portal of the multi-cloud management platform

## Documentation

Project documents are kept in the [docs/](docs/) folder, grouped by purpose.

- [API (Swagger)](docs/api/index.html)
- [Manual testing](docs/manual-testing/)

---

## Installation

mc-web-console is one subsystem of the M-CMP platform. It depends on **mc-iam-manager** (authentication/menu/RBAC) and **mc-infra-manager** (multi-cloud infra API) being reachable, and its menu catalog (`conf/webconsole_menu_resources.yaml`, see [Menu Catalog](#menu-catalog-canonical-source) below) is the platform-wide canonical source that mc-iam-manager seeds itself from.

### Recommended: install the whole platform with mc-admin-cli

For a new environment, use [mc-admin-cli](https://github.com/m-cmp/mc-admin-cli)'s `installAll.sh` — it is the **unified installer** for the whole M-CMP platform (mc-infra-manager/cb-tumblebug, mc-iam-manager, mc-web-console, and the rest of the microservices) and brings everything up together via Docker Compose, including seeding mc-iam-manager's menu/role data from this repo.

```bash
git clone https://github.com/m-cmp/mc-admin-cli.git -b v1.0.0
cd mc-admin-cli/conf/docker/conf/mc-iam-manager
cp .env.setup .env   # edit: platform admin ID/password and other REQUIRE-marked values
cd ../../../../bin
./installAll.sh
```

See mc-admin-cli's [README](https://github.com/m-cmp/mc-admin-cli#readme) (Quick Start / Quick Guide) for the full walkthrough, deployment modes, and troubleshooting. Once it finishes, mc-web-console is reachable at `https://<server>:3001` with default credentials `mcmp` / `mcmp_password`.

### Local development (contributors)

mc-web-console runs as **two separate Echo servers**: `api/` (backend API / proxy to mc-iam-manager, mc-infra-manager, and the other microservices, port 3000) and `front/` (HTML templates + static assets, port 3001). The ports come from `MC_WEB_CONSOLE_API_PORT` / `MC_WEB_CONSOLE_FRONT_PORT` in `conf/.env.sample`. If `MC_WEB_CONSOLE_API_PORT` is not set, `api/` falls back to 3001 and collides with `front/`, so always set it.

**API access** — `api/` (3000) is a public API, not only a backend for `front/`: other frameworks and clients sign in with `POST /api/auth/login` and call the services with the returned `access_token`. Every `api/` route except `/readyz` and `/api/auth/{login,refresh,signup}` requires that token (`Authorization: Bearer <token>`); requests without a valid token get `401`. With `MC_WEB_CONSOLE_USE_IAM=true` the token is verified against mc-iam-manager's `/api/auth/certs`, otherwise against the local `MC_WEB_CONSOLE_JWT_SECRET`. With `MC_WEB_CONSOLE_USE_IAM=true`, if the API has never received usable signing keys and cannot fetch them from mc-iam-manager (connection error, timeout of 3 seconds, error status or unusable response), tokens that are otherwise well-formed and not expired get `503` instead of `401`: retry later rather than signing in again. Once keys have been received, an unknown key id is `401` even while mc-iam-manager is unavailable. Browsers use `front/` (3001), which forwards `/api/*` to `api/` with the signed-in user's token.

**Prerequisites**
- Go 1.25+ ([install guide](https://go.dev/doc/install))
- Node.js 18+ and npm (for `front/`'s webpack build)
- A reachable mc-iam-manager instance (and mc-infra-manager, for infra-resource screens) — either one you run locally, or a shared dev/stage instance

**1. Clone and configure**
```bash
git clone https://github.com/m-cmp/mc-web-console.git
cd mc-web-console
cp conf/.env.sample conf/.env
# edit conf/.env — MC_WEB_CONSOLE_* ports, Postgres connection, MC_WEB_CONSOLE_USE_IAM, etc.
```
The servers read environment variables only; they do not load `conf/.env` themselves. The sample uses `export` lines, so `source conf/.env` in each terminal before starting a server.

`MC_WEB_CONSOLE_POSTGRES_HOST` turns the database on: when it is set, `api/` connects and migrates at boot and exits if that fails; when it is empty, `api/` runs without a database (session management disabled). Replace the sample's placeholder values, or clear `MC_WEB_CONSOLE_POSTGRES_HOST`.

Variables the code reads that are not in `conf/.env.sample`:
- `MC_WEB_CONSOLE_API_SCHEME` (`front/`, default `http`): scheme `front/` uses to reach `api/`.
- `MC_WEB_CONSOLE_USE_REGISTRY_URL` (`api/`, default `true`): in IAM mode, use the base URLs from mc-iam-manager's framework registry instead of `conf/api.yaml`.
- `MC_WEB_CONSOLE_INFRA_MANAGER_URL`, `MC_WEB_CONSOLE_INFRA_MANAGER_USER`, `MC_WEB_CONSOLE_INFRA_MANAGER_PASS` (`front/`): `front/` calls mc-infra-manager directly for file upload and remote commands. The registry address is a Docker network name, so when `front/` runs outside that network, set the URL (and the basic-auth account, default `default` / `default`) here.

**Registry lookup account (IAM mode)** — with `MC_WEB_CONSOLE_USE_IAM=true` the API server reads the framework registry (base URLs, API list and framework credentials) from mc-iam-manager's `POST /api/mcmp-apis/list`, which mc-iam-manager allows to platformAdmin only. Set `MC_WEB_CONSOLE_IAM_SERVICE_ID` / `MC_WEB_CONSOLE_IAM_SERVICE_PASSWORD` to a platformAdmin account (in mc-admin-cli, the same values as `MC_IAM_MANAGER_PLATFORMADMIN_ID` / `MC_IAM_MANAGER_PLATFORMADMIN_PASSWORD`): the API server signs in with it (`Login` in `conf/api.yaml`), keeps the token in memory until shortly before it expires, and signs in again once if mc-iam-manager answers `401`. If either variable is empty, the registry is looked up with the requesting user's token as before, so requests from non-admin users fall back to `conf/api.yaml` until an admin's request loads the registry. The startup log says which of the two is used (the password is never logged). Self mode (`MC_WEB_CONSOLE_USE_IAM=false`) ignores both variables.

`conf/api.yaml` (committed, not a `.sample`) holds `services` (per framework: `version`, `baseurl`, `auth`) and `serviceActions` (per framework: operationId → method and resource path). `api/` uses it to proxy `POST /api/<framework>/<operationId>`. Update `services.mc-iam-manager.baseurl` / `services.mc-infra-manager.baseurl` to point at the instances you're using; `api/` calls them, so they must be reachable from the `api/` host. The `*-fe` entries (for example `mc-workflow-manager-fe`) are opened by the browser in iframes, so they must be addresses the browser can reach — not `localhost`/`127.0.0.1` unless the browser runs on the same host. In IAM mode, base URLs registered in mc-iam-manager's framework registry take precedence over these.

**2. Build and run**
```bash
# api — reads ../conf/api.yaml relative to the working directory, so run it from api/
source conf/.env
cd api && go build -o ../bin/mc-web-console-api ./cmd && ../bin/mc-web-console-api

# front (separate terminal)
source conf/.env
cd front && npm ci && npm run build && go build -o ../bin/mc-web-console-front ./cmd/app && ../bin/mc-web-console-front
```
Use `npm ci`, not `npm install`: `front/package-lock.json` is committed and the Docker builds install from it with `npm ci`, so local builds get the same dependency versions. `npm run build` also writes the license notices of the bundled third-party packages to `front/public/assets/third-party-licenses.txt`. Templates are embedded into the `front/` binary, while static assets are served from `public/assets` relative to the working directory, so run `front/` from `front/` as above.

For active `front/` development, `npm run dev` (webpack `--watch`) rebuilds static assets automatically, and `MC_WEB_CONSOLE_FRONT_DEV=true` makes `front/` load templates from disk so template changes show on browser refresh without rebuilding the binary. Go changes in `api/` or `front/` still need a manual rebuild.

**3. Verify**
```bash
curl http://localhost:3001/readyz
```
Then open `http://<host>:3001/auth/login` — you should reach the login screen and be able to sign in as a user created in mc-iam-manager.

### Menu Catalog (canonical source)

`conf/webconsole_menu_resources.yaml` in this repo is the **platform-wide canonical menu catalog** — every menu item's id, hierarchy, and (for embedded microservice screens) `viewtype`/`frameworkservice`/`path`. mc-iam-manager does not maintain its own menu definitions. How the file is used depends on the mode:

- **IAM mode** (`MC_WEB_CONSOLE_USE_IAM=true`, the mc-admin-cli default): the catalog is seeded into mc-iam-manager's `mcmp_menus` table **once, at first install**. mc-admin-cli bundles a copy of this file under `conf/docker/conf/mc-web-console/api/conf/` and mounts it into the mc-iam-manager container (`MC_WEB_CONSOLE_MENUYAML` points at the mounted path; a URL is also accepted). After that the IAM DB is the source of truth — menus and role-menu mappings are edited through the console's Menus / Roles screens (or mc-iam-manager's `/api/menus*` APIs), and the console reads the full menu (`/api/menus/list`) and the caller's role-filtered menu (`/api/users/menus/list`) from IAM. Re-running the seed skips when menus already exist; an operator can explicitly `force` a re-seed (role mappings are backed up first) — see mc-iam-manager's README "Menu Management". So changing this file affects existing deployments only when someone updates the mc-admin-cli copy and forces a re-seed.
- **self mode** (`MC_WEB_CONSOLE_USE_IAM=false`): the API server loads this file at boot and answers the menu queries (`GetAllAvailableMenus`, `Getmenuresources`, `listMenus`) from it directly — full menu = role menu, no IAM round trip. Screens that only work with IAM (Menus, Roles, CSP Roles, Cloud Overview's Setup Status) are hidden from the local list (`api/internal/handler/menu_local.go`).

# GRC Platform Webapp

The GRC Platform Webapp is the React single-page application for a governance, risk, and compliance platform. It hosts the **Audit Hub** — run
SOC 2 / HIPAA / ISO 27001 audits: controls, evidence collection,
population/sample workflows, and review.

The **Risk Hub** and **Admin Console** are served from One WSO2
(`/security/risk`, `/security/admin`), not from this app. This app stays
because external auditors, who can't use One WSO2, work in the Audit Hub here.

The app authenticates users through **Asgardeo** (or WSO2 Identity Server) and
talks to the GRC Platform **Go backend** over REST. Access is role-gated.

## Tech Stack

| Area | Technology |
|------|------------|
| UI | [React 19](https://react.dev/), [TypeScript](https://www.typescriptlang.org/), [Vite 7](https://vite.dev/) |
| Design system | [Oxygen UI](https://github.com/wso2/oxygen-ui) (`@wso2/oxygen-ui` 0.13.0, plus `@wso2/oxygen-ui-charts-react` and `@wso2/oxygen-ui-icons-react`) |
| Data fetching | [TanStack Query 5](https://tanstack.com/query/latest) |
| Routing | [React Router 7](https://reactrouter.com/) |
| Authentication | [@asgardeo/react](https://github.com/asgardeo/asgardeo-auth-react-sdk) (with `@asgardeo/browser` and `@asgardeo/react-router`) |
| Session | [react-idle-timer](https://idletimer.dev/) (idle-timeout session guard) |

## Prerequisites

- [Node.js](https://nodejs.org/) 20+ (LTS recommended)
- npm 10+
- (Optional) A running GRC Platform Go backend for real data
- (Optional) An Asgardeo organisation with a registered SPA application — only
  needed once you switch off mock auth

## Getting Started

### 1. Install dependencies

```bash
npm install --legacy-peer-deps
```

> `--legacy-peer-deps` is required because `@wso2/oxygen-ui` pins an exact React
> peer version.

### 2. Configure the app

Configuration is **not** read from `.env` files. The browser loads a runtime
`public/config.js` (referenced in `index.html`) which sets `window.config`
before the React bundle starts.

Create a `public/config.js` (excluded from git) with **mock auth enabled**
so you can start immediately without Asgardeo or a backend:

```javascript
window.config = {
  // Bypass Asgardeo for local development. Set to false to use real auth.
  GRC_PLATFORM_MOCK_AUTH: true,

  GRC_PLATFORM_AUTH_BASE_URL: "https://api.asgardeo.io/t/<your-org>",
  GRC_PLATFORM_AUTH_CLIENT_ID: "<your-client-id>",
  GRC_PLATFORM_AUTH_SIGN_IN_REDIRECT_URL: "http://localhost:3000/",
  GRC_PLATFORM_AUTH_SIGN_OUT_REDIRECT_URL: "http://localhost:3000/",

  GRC_PLATFORM_BACKEND_BASE_URL: "http://localhost:8081",

  GRC_PLATFORM_THEME: "acrylicOrange",
  GRC_PLATFORM_LOG_LEVEL: "DEBUG",
};
```

Values are read **once at page load** — restart the dev server (or hard-refresh)
after editing `config.js`.

### 3. Run the webapp

```bash
npm run dev
```

Open [http://localhost:3000](http://localhost:3000). The root path redirects to
`/audit/dashboard`.

## Available Scripts

| Command | Description |
|---------|-------------|
| `npm run dev` | Start the Vite dev server on port 3000 |
| `npm run build` | Type-check (`tsc -b`) and build to `dist/` |
| `npm run preview` | Serve the production build locally |
| `npm run lint` | Run ESLint |

## Configuration Keys

| Key | Required | Description |
|-----|----------|-------------|
| `GRC_PLATFORM_MOCK_AUTH` | No | `true` bypasses Asgardeo and signs in a local "Dev User". Set `false`/omit for real auth. |
| `GRC_PLATFORM_AUTH_BASE_URL` | When not mocking | Asgardeo/IS tenant base URL (e.g. `https://api.asgardeo.io/t/<org>`) |
| `GRC_PLATFORM_AUTH_CLIENT_ID` | When not mocking | OAuth 2.0 SPA client ID |
| `GRC_PLATFORM_AUTH_SIGN_IN_REDIRECT_URL` | When not mocking | Post-login redirect (must match the IdP callback allowlist) |
| `GRC_PLATFORM_AUTH_SIGN_OUT_REDIRECT_URL` | When not mocking | Post-logout redirect (must match the IdP logout allowlist) |
| `GRC_PLATFORM_BACKEND_BASE_URL` | For real data | GRC backend REST base URL (no trailing slash) |
| `GRC_PLATFORM_THEME` | No | Oxygen UI theme: `acrylicOrange` (default), `acrylicPurple`, `highContrast`, `classic` |
| `GRC_PLATFORM_LOG_LEVEL` | No | Console log level: `ERROR` (default), `WARN`, `INFO`, `DEBUG`. The supplied `config.js` sets this to `DEBUG` for local development. |

### Authentication modes

- **Mock (default):** `GRC_PLATFORM_MOCK_AUTH: true` — no Asgardeo needed. The
  auth guard is bypassed and the header shows a local "Dev User".
- **Real:** set `GRC_PLATFORM_MOCK_AUTH` to `false` and fill the `GRC_PLATFORM_AUTH_*`
  keys. Register a **Single Page Application** in Asgardeo and align its
  callback/logout URLs with the redirect keys above.

## Role-Based Access Control (RBAC)

Access is enforced at the Go backend and gated in the UI by privilege claims from
Asgardeo, checked via each module's privilege-guard component (see
[Modules](#modules)).

**Key decisions:**

- **Compliance Admin** is the only role that creates and configures controls (sets owners, due dates, auditor POC). Controls are set up when an audit is created, not by the compliance team.
- **Compliance Team** members are assigned as process owners by the admin. Their scope is limited to submitting evidence and adding comments on controls assigned to them.

## Control Workflow

Controls follow different status lifecycles depending on their requirement type. Both flows share the same evidence review cycle at the end.

### Design (`requirementType = DESIGN`)

Design controls require the compliance team to upload a document proving a policy or configuration is in place.

```
EVIDENCE_PENDING
  → EVIDENCE_INTERNAL_REVIEW    (team submits evidence)
  → EVIDENCE_UNDER_VALIDATION   (internal admin approves)
  → COMPLETE                    ✅
  ↩ EVIDENCE_PENDING            (internal admin OR auditor rejects at any review stage)
```

**Actors:**
- **Compliance Team** — submits evidence when status is `EVIDENCE_PENDING`
- **Internal Compliance Admin** — reviews at `EVIDENCE_INTERNAL_REVIEW`; approve → `EVIDENCE_UNDER_VALIDATION`; reject → `EVIDENCE_PENDING`
- **External Auditor** — validates at `EVIDENCE_UNDER_VALIDATION`; approve → `COMPLETE`; reject → `EVIDENCE_PENDING`
- **External Auditor Admin** — an External Auditor who also manages a list of external auditors (set by a Compliance Admin on the Users page). Sees and does exactly what an External Auditor can, for their own controls and for the controls assigned to the auditors they manage, e.g. to cover an absent auditor. History shows the admin as the actor, "on behalf of" the assigned auditor.

### Operational Effectiveness (`requirementType = OE`)

OE controls require the team to first provide a full **population list**. The auditor selects a statistical **sample** from that list, then the team submits evidence only for the sampled items.

**Population cycle:**
```
POPULATION_PENDING
  → POPULATION_INTERNAL_REVIEW    (team submits population file)
  → POPULATION_UNDER_VALIDATION   (internal admin approves)
  → SUBMITTED_SAMPLE              ✅ (auditor accepts + selects samples)
  ↩ POPULATION_PENDING            (internal admin rejects)
  ↩ POPULATION_NEED_CLARIFICATION (auditor rejects → team resubmits → POPULATION_INTERNAL_REVIEW)
```

**Evidence cycle (after `SUBMITTED_SAMPLE`):**
```
SUBMITTED_SAMPLE
  → EVIDENCE_INTERNAL_REVIEW    (team submits per-sample evidence)
  → EVIDENCE_UNDER_VALIDATION   (internal admin approves)
  → COMPLETE                    ✅
  ↩ EVIDENCE_PENDING            (internal admin OR auditor rejects → team resubmits → EVIDENCE_INTERNAL_REVIEW)
```

**Status colour reference:**

| Status | Used by | Colour |
|---|---|---|
| Population Pending | OE | Grey |
| Population Internal Review | OE | Amber |
| Population Under Validation | OE | Purple |
| Population Need Clarification | OE | Red |
| Submitted Sample | OE | Cyan |
| Evidence Pending | Both | Orange |
| Evidence Internal Review | Both | Amber |
| Evidence Under Validation | Both | Purple |
| Complete | Both | Green |

- **Auditor POC** is assigned per control by the compliance admin. They perform the external validation step.

## Project Structure

```text
webapp/
├── public/
│   └── config.js            # Runtime config (window.config), loaded by index.html
├── src/
│   ├── components/          # Shared UI: header, sidebar, footer, error pages, banners
│   ├── config/              # Reads window.config (auth, api, theme, logger)
│   ├── constants/           # Shared constants
│   ├── context/             # App-wide providers (loader, error/success banners, logger)
│   ├── hooks/               # Shared hooks (logger, auth API client, responsive)
│   ├── layouts/             # App shell, auth guard, error layout
│   ├── modules/             # Feature modules
│   │   └── audit/           # Audit Hub — pages, routes.tsx, nav.ts
│   ├── providers/           # Cross-cutting providers (idle-timeout session guard)
│   ├── utils/               # Shared utilities
│   ├── App.tsx              # Routes
│   ├── AppWithConfig.tsx    # Providers (Asgardeo, Query, theme, logger)
│   └── main.tsx             # Entry point
├── index.html               # Loads /config.js before the bundle
└── vite.config.ts           # Aliases, dev server port, env prefix
```

### Modules

Domain code lives under `src/modules/`. Each module owns its pages, routes
(`routes.tsx`), sidebar nav (`nav.ts`), and privilege constants
(`privileges.ts`), which the shared `App.tsx` and `SideBar.tsx` import and
spread (see the registration pattern below).

| Module | Base path | Purpose |
|--------|-----------|---------|
| `audit` | `/audit` | Audit Hub — controls, evidence, audit workflows |

Each module owns these files/folders:

```
src/modules/audit/
├── routes.tsx    → auditRoutes
├── nav.ts        → auditNav
├── privileges.ts → AuditPrivilege
├── api/
├── hooks/
├── components/
│   └── AuditPrivilegeGuard.tsx
└── pages/...
      ↓ imported & spread by ↓
App.tsx:      <Route>{auditRoutes}</Route>
sections.ts:  SECTIONS = [auditNav]   (the nav registry SideBar and
                                      LandingRedirect both render from)
```

`privileges.ts` values must match `privilege_name` in the backend's privilege
table exactly. Routes and nav items are gated by privilege using each
module's privilege-guard component (`AuditPrivilegeGuard.tsx`), which reads the current user's privileges and
redirects/hides when the required one is missing.

This **registration pattern** keeps each module's work in its own files, so
adding a module doesn't mean editing another module's code.

**To add a page** (e.g. an Audit controls list):

1. Create the page in `src/modules/audit/pages/`.
2. Register its route in `src/modules/audit/routes.tsx`.
3. Add its sidebar item in `src/modules/audit/nav.ts`.

You never edit `App.tsx` or `components/side-nav-bar/` for normal page work —
they just import and spread each module's `routes` / `nav`. Adding a whole new
module means registering it in three shared files: its routes in `App.tsx`, its
`NavSection` in `sections.ts`, and its privilege resolver in
`useSectionPrivileges.ts`.

**Ownership / conflict map:**

| File | Edited by | Conflict risk |
|------|-----------|---------------|
| `modules/audit/{routes,nav}` + `pages/**` | Audit owner only | none |
| `App.tsx`, `side-nav-bar/{sections,useSectionPrivileges}.ts` | only when adding a whole new module | near-zero |

## Import Aliases

Defined in `vite.config.ts` and `tsconfig.app.json` — prefer these over deep
relative imports:

| Alias | Resolves to |
|-------|-------------|
| `@/` | `src/` |
| `@assets/` | `src/assets/` |
| `@components/` | `src/components/` |
| `@config/` | `src/config/` |
| `@constants/` | `src/constants/` |
| `@context/` | `src/context/` |
| `@hooks/` | `src/hooks/` |
| `@layouts/` | `src/layouts/` |
| `@modules/` | `src/modules/` |
| `@providers/` | `src/providers/` |
| `@utils/` | `src/utils/` |

## Logging

A small logger respects `GRC_PLATFORM_LOG_LEVEL`. Use the `useLogger` hook:

```typescript
import { useLogger } from "@hooks/useLogger";

const logger = useLogger();
logger.info("Loaded assigned controls");
```

Configuration is resolved in `src/config/loggerConfig.ts`.

## Troubleshooting

| Symptom | Likely cause |
|---------|--------------|
| `npm install` fails on peer deps | Use `npm install --legacy-peer-deps` (oxygen-ui pins React) |
| Blank page / console error at startup | `public/config.js` missing or malformed |
| Stuck on a login redirect | `GRC_PLATFORM_MOCK_AUTH` is `false` but `GRC_PLATFORM_AUTH_*` keys are empty or mismatched with the IdP |
| Config change not applied | Restart the dev server or hard-refresh; `config.js` is read once at load |
| API 401 / no data | Backend not running, wrong `GRC_PLATFORM_BACKEND_BASE_URL`, or token not forwarded |
| VS Code shows import errors but `npm run build` passes | Restart the TS server: ⌘⇧P → "TypeScript: Restart TS Server" |

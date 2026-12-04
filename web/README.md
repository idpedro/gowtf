# gowtf admin

Admin for building and testing workflows against the gowtf API. TanStack Start, React, Tailwind v4 and Vite.

From the repo root: `task web` (or `task dev` for API, worker and admin together). The dev server runs on http://localhost:3000 and proxies `/api/*` to the Go API (`GOWTF_API_URL` in the root `.env`).

Layout: `src/routes/` holds thin route files; each screen's queries and components live in `src/features/<feature>/`, named after the backend module they talk to. Conventions: `../docs/conventions/web.md`.

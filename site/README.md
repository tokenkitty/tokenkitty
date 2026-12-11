# Tokenkitty documentation site

The source of the public docs, built with [VitePress](https://vitepress.dev). Pages are Markdown files; the sidebar and navigation are in `.vitepress/config.ts`.

```sh
task site:dev      # live preview at http://localhost:5173
task site:build    # builds into .vitepress/dist, and fails on a dead link between pages
```

Without `task`: `cd site && npm ci && npm run dev`.

## Publishing

The live site is published to GitHub Pages by `.github/workflows/docs.yml` whenever something under `site/` changes on `main`. The workflow builds with `SITE_URL=https://tokenkitty.github.io/tokenkitty`.

The path in `SITE_URL` becomes the site's base path (`/tokenkitty/`), so a site on its own host name (`https://docs.example.com`) is built at `/` with the same setting. Build with a `SITE_URL` that matches where you serve the files: a build for `/tokenkitty/` does not work when served from the root.

## Container image

`site/Dockerfile` builds the site and serves it with nginx as a non-root user on port 8080. The context is this folder.

```sh
docker build -t tokenkitty-site site
docker build --build-arg SITE_URL=https://docs.example.com -t tokenkitty-site site   # with the public address
docker run --rm -p 8080:8080 tokenkitty-site
```

`SITE_URL` turns on absolute social-preview links and a sitemap; without it neither is produced. Give the image a `SITE_URL` without a path (`https://docs.example.com`), because nginx serves from the root. The image answers `/healthz`, serves clean URLs (`/faq`), returns the custom 404 page with status 404, caches the hashed files under `/assets/` for a year and checks pages on every visit.

## Dependencies

`package.json` overrides `vite` to a patched 6.x release. VitePress 1.6 depends on Vite 5, which has open security advisories that are fixed only from Vite 6.4.x on. They affect the development server (`task site:dev`), not the built site, but there is no reason to keep them. The build, the pages and the interactive parts (tabs, code groups, search) were compared before and after and are identical.

Dependabot does not update overrides. When Vite publishes another security fix, raise the version in `package.json` by hand, run `npm install` and `npm audit`, and check the build. Remove the override once a stable VitePress release depends on a patched Vite.

## Writing rules

- **Every statement must be true of the code.** Check a claim against the source or a test before you write it, and say what was and wasn't verified. The per-source "tested with" lines come from `collector/sources/<tool>/README.md`: change them together.
- **The sample payload is real output.** Regenerate it with `tokenkitty scan --dry-run` when the event schema changes.
- **Write for someone deciding whether to install it**: plain words, the facts first, and limits stated next to the feature, not hidden below.
- **No planning notes.** Don't copy from private working documents. Write each page fresh for an outside reader.
- Put new pages in the sidebar in `.vitepress/config.ts`.

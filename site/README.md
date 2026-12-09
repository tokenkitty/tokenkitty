# Tokenkitty documentation site

The source of the public docs, built with [VitePress](https://vitepress.dev). Pages are Markdown files; the sidebar and navigation are in `.vitepress/config.ts`.

```sh
task site:dev      # live preview at http://localhost:5173
task site:build    # builds into .vitepress/dist, and fails on a dead link between pages
```

Without `task`: `cd site && npm ci && npm run dev`.

## Container image

`site/Dockerfile` builds the site and serves it with nginx as a non-root user on port 8080. The context is this folder.

```sh
docker build -t tokenkitty-site site
docker build --build-arg SITE_URL=https://docs.example.com -t tokenkitty-site site   # with the public address
docker run --rm -p 8080:8080 tokenkitty-site
```

`SITE_URL` turns on absolute social-preview links and a sitemap; without it neither is produced. The image answers `/healthz`, serves clean URLs (`/faq`), returns the custom 404 page with status 404, caches the hashed files under `/assets/` for a year and checks pages on every visit.

## Writing rules

- **Every statement must be true of the code.** Check a claim against the source or a test before you write it, and say what was and wasn't verified. The per-source "tested with" lines come from `collector/sources/<tool>/README.md`: change them together.
- **The sample payload is real output.** Regenerate it with `tokenkitty scan --dry-run` when the event schema changes.
- **Write for someone deciding whether to install it**: plain words, the facts first, and limits stated next to the feature, not hidden below.
- **No planning notes.** Don't copy from private working documents. Write each page fresh for an outside reader.
- Put new pages in the sidebar in `.vitepress/config.ts`.

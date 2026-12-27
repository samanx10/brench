# Files that only work at the origin root

The brench site is a GitHub Pages **project** site, served under
`https://samanx10.github.io/brench/`. Crawlers read `robots.txt` only from
`https://samanx10.github.io/robots.txt`, and RFC 9116 puts `security.txt` at
`https://samanx10.github.io/.well-known/security.txt`. A file in this folder is
published under `/brench/.well-known-suggested/`, where nothing looks for it,
so these are suggestions for the owner, not live files.

To make them live, the owner copies them into the user-site repository
`samanx10/samanx10.github.io` (at its root and `.well-known/`), or moves the
site to a custom domain and puts them in `site/`. See "Root files for the site"
in `docs/maintainers.md`.

- `robots.txt`: allows everything and names the sitemap.
- `security.txt`: points to private security advisories. `Expires` is required
  by RFC 9116 and must be renewed before that date.

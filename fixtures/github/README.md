# GitHub pull request fixtures

Hand-written responses in the shape GitHub documents (REST API version
2026-03-10 and GraphQL, docs checked 2026-12-07), trimmed to the fields the
sync reads plus a few it must ignore. **Not recorded from a live
organization.** Logins, repos and emails are made up.

- `repos_acme.json`: `GET /orgs/acme/repos`
- `pulls_api.json`: `GET /repos/acme/api/pulls?state=closed&sort=updated&direction=desc`
  (most recently updated first; the last PR is older than the sync window)
- `pulls_web.json`: the same for `acme/web`, with a deleted author (`user: null`)
- `graphql_emails.json`: `POST /graphql` with `user(login).organizationVerifiedDomainEmails(login: "acme")`

PR titles and bodies contain `CANARY` text: the sync must never store them.

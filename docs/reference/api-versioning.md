## API versioning policy

LabKit is an internal tool with one server and one CLI that ship together.
The HTTP API therefore has a single, unversioned prefix: `/api`.

### Rules

- There is exactly one API, under `/api`. Breaking changes are made in place;
  the CLI is updated in the same change and students run `labkit update`.
- JSON is produced from explicit DTOs with snake_case `json` tags. Never
  serialise a Go struct that has no tags.
- The former `/api/v1/*` and `/api/v2/*` prefixes answer `410 Gone` with
  error code `client_outdated` and the message
  「CLI 版本过旧，请运行 labkit update」, so an old CLI fails with an
  actionable message instead of a bare 404.

### Older versions

The last state with the versioned API (single-problem labs, `/api/v1`,
`/api/v2`) is tagged `legacy/api-v1`. Anyone who still needs it can check
out that tag; it is not maintained.

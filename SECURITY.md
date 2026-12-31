# Security policy

## Reporting a vulnerability

Report vulnerabilities privately: open the repository's Security tab and choose Report a
vulnerability. This creates a private advisory only maintainers can see. Do not use a public
issue. If private reporting is unavailable, contact the maintainers privately through GitHub.

## Known residual risk: `fetch_ad` and `capture_lead`

`fetch_ad`, and `capture_lead` when it is given a `url` without the ad's text, send an address
the client's model wrote to a host it chose. A model misled by
a hostile job ad can still put short strings from the Owner's data in that address, within
its limits (2,000 characters, 1,024 in the query string). Rolecall refuses local and
private hosts but cannot tell a job ad's address from any other. Set the MCP client to ask
before each such call and check the host. Each call is recorded, by host, in the
Workspace's `.rolecall-activity.log` (docs/reference/mcp.md), so the Owner can review which hosts were
contacted.
